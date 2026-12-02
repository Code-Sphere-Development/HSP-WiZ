package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	discoverWindow   = 2500 * time.Millisecond // how long replies are collected
	discoverInterval = 600 * time.Millisecond  // between the repeated requests
	maxFound         = 256
	maxNetworks      = 8
)

// foundBulb is a device that answered the broadcast.
type foundBulb struct {
	MAC    string // aa:bb:cc:dd:ee:ff
	IP     netip.Addr
	Module string // may be empty
}

// discoverer finds devices in the local networks.
type discoverer interface {
	// discover returns the devices found (sorted by IP) and the number of
	// networks searched.
	discover(ctx context.Context) ([]foundBulb, int, error)
}

// bcastTarget is one broadcast: sent from the local address to dst.
type bcastTarget struct{ local, dst netip.Addr }

type ifaceInfo struct {
	Name  string
	Flags net.Flags
	Addrs []netip.Prefix
}

func systemInterfaces() ([]ifaceInfo, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []ifaceInfo
	for _, ifc := range ifs {
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		info := ifaceInfo{Name: ifc.Name, Flags: ifc.Flags}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				if p, ok := netip.AddrFromSlice(ipn.IP); ok {
					ones, _ := ipn.Mask.Size()
					info.Addrs = append(info.Addrs, netip.PrefixFrom(p.Unmap(), ones))
				}
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// virtualPrefixes are interface names that are not the home LAN: loopback,
// container and VM bridges, tunnels, Apple's peer-to-peer interfaces.
var virtualPrefixes = []string{"lo", "docker", "veth", "br-", "virbr", "cni", "flannel", "cali", "tun", "tap", "utun",
	"awdl", "llw", "bridge", "vmnet", "vboxnet", "tailscale", "wg", "zt", "anpi", "ap"}

func virtualInterface(name string) bool {
	n := strings.ToLower(name)
	return slices.ContainsFunc(virtualPrefixes, func(p string) bool { return strings.HasPrefix(n, p) })
}

// directedBroadcast is the broadcast address of an IPv4 network.
func directedBroadcast(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	host := ^uint32(0) >> p.Bits()
	v := uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
	v |= host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// broadcastTargets lists, for every private IPv4 network of an up,
// non-loopback, non-virtual interface (at most maxNetworks), the directed
// broadcast and the limited broadcast, both sent from the interface address.
func broadcastTargets(ifs []ifaceInfo) []bcastTarget {
	var out []bcastTarget
	nets := 0
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || virtualInterface(ifc.Name) {
			continue
		}
		for _, p := range ifc.Addrs {
			a := p.Addr()
			if !a.Is4() || !a.IsPrivate() || p.Bits() > 30 || nets >= maxNetworks {
				continue
			}
			nets++
			out = append(out,
				bcastTarget{local: a, dst: directedBroadcast(p)},
				bcastTarget{local: a, dst: netip.AddrFrom4([4]byte{255, 255, 255, 255})})
		}
	}
	return out
}

// udpDiscoverer broadcasts getSystemConfig and the app's registration probe
// and collects the replies.
type udpDiscoverer struct {
	port     int
	targets  func() ([]bcastTarget, error) // nil: the system's networks
	window   time.Duration
	interval time.Duration
}

func (d udpDiscoverer) discover(ctx context.Context) ([]foundBulb, int, error) {
	port, window, interval := d.port, d.window, d.interval
	if port == 0 {
		port = wizPort
	}
	if window == 0 {
		window = discoverWindow
	}
	if interval == 0 {
		interval = discoverInterval
	}
	var targets []bcastTarget
	if d.targets != nil {
		var err error
		if targets, err = d.targets(); err != nil {
			return nil, 0, err
		}
	} else {
		ifs, err := systemInterfaces()
		if err != nil {
			return nil, 0, err
		}
		targets = broadcastTargets(ifs)
	}
	var (
		mu    sync.Mutex
		found = map[string]foundBulb{}
		wg    sync.WaitGroup
	)
	nets := map[netip.Addr]bool{}
	for _, t := range targets {
		nets[t.local] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, b := range listen(ctx, t, port, window, interval) {
				mu.Lock()
				old, ok := found[b.MAC]
				if !ok && len(found) < maxFound || ok {
					if ok && b.Module == "" {
						b.Module = old.Module
					}
					found[b.MAC] = b
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	out := make([]foundBulb, 0, len(found))
	for _, b := range found {
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b foundBulb) int { return a.IP.Compare(b.IP) })
	return out, len(nets), ctx.Err()
}

// listen sends the probes to one target and returns who answered.
func listen(ctx context.Context, t bcastTarget, port int, window, interval time.Duration) []foundBulb {
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(t.local, 0)))
	if err != nil {
		return nil
	}
	defer conn.Close()
	dst := net.UDPAddrFromAddrPort(netip.AddrPortFrom(t.dst, uint16(port)))
	probes := [][]byte{
		mustJSON(map[string]any{"method": "registration", "params": map[string]any{
			"phoneMac": "AAAAAAAAAAAA", "register": false, "phoneIp": t.local.String(), "id": "1"}}),
		mustJSON(map[string]any{"method": "getSystemConfig", "params": map[string]any{}}),
	}
	end := time.Now().Add(window)
	if d, ok := ctx.Deadline(); ok && d.Before(end) {
		end = d
	}
	next := time.Now()
	var out []foundBulb
	buf := make([]byte, maxReply)
	for time.Now().Before(end) && ctx.Err() == nil {
		if !time.Now().Before(next) {
			for _, p := range probes {
				_, _ = conn.WriteToUDP(p, dst)
			}
			next = next.Add(interval)
		}
		wake := next
		if end.Before(wake) {
			wake = end
		}
		_ = conn.SetReadDeadline(wake)
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				continue // send again or finish
			}
			break
		}
		ip := from.Addr().Unmap()
		if !ip.IsPrivate() && !ip.IsLoopback() {
			continue
		}
		var r struct {
			Method string `json:"method"`
			Result struct {
				Mac        string `json:"mac"`
				ModuleName string `json:"moduleName"`
			} `json:"result"`
		}
		if json.Unmarshal(buf[:n], &r) != nil {
			continue
		}
		mac := normalizeMAC(r.Result.Mac)
		if mac == "" {
			continue
		}
		out = append(out, foundBulb{MAC: mac, IP: ip, Module: r.Result.ModuleName})
	}
	return out
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
