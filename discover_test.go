package main

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"
)

func TestDirectedBroadcast(t *testing.T) {
	cases := map[string]string{
		"192.168.1.20/24":  "192.168.1.255",
		"10.1.2.3/16":      "10.1.255.255",
		"172.16.5.9/30":    "172.16.5.11",
		"192.168.1.130/25": "192.168.1.255",
		"192.168.1.5/23":   "192.168.1.255",
	}
	for in, want := range cases {
		if got := directedBroadcast(netip.MustParsePrefix(in)); got.String() != want {
			t.Errorf("directedBroadcast(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestBroadcastTargets(t *testing.T) {
	up := net.FlagUp | net.FlagBroadcast
	ifs := []ifaceInfo{
		{Name: "en0", Flags: up, Addrs: []netip.Prefix{netip.MustParsePrefix("192.168.1.20/24"), netip.MustParsePrefix("fe80::1/64")}},
		{Name: "lo0", Flags: up | net.FlagLoopback, Addrs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/8")}},
		{Name: "docker0", Flags: up, Addrs: []netip.Prefix{netip.MustParsePrefix("172.17.0.1/16")}},
		{Name: "eth1", Flags: 0, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.5/24")}},  // down
		{Name: "eth2", Flags: up, Addrs: []netip.Prefix{netip.MustParsePrefix("8.8.8.8/24")}},  // public
		{Name: "eth3", Flags: up, Addrs: []netip.Prefix{netip.MustParsePrefix("10.9.0.5/32")}}, // host route
	}
	got := broadcastTargets(ifs)
	want := []bcastTarget{
		{netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("192.168.1.255")},
		{netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("255.255.255.255")},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("targets = %v, want %v", got, want)
	}
}

func TestBroadcastTargetsBounded(t *testing.T) {
	var ifs []ifaceInfo
	for i := 0; i < 20; i++ {
		ifs = append(ifs, ifaceInfo{Name: "eth" + strconv.Itoa(i), Flags: net.FlagUp,
			Addrs: []netip.Prefix{netip.MustParsePrefix("10." + strconv.Itoa(i) + ".0.5/24")}})
	}
	if n := len(broadcastTargets(ifs)); n != 2*maxNetworks {
		t.Errorf("%d targets, want %d", n, 2*maxNetworks)
	}
}

// A loopback "network": the target is the fake bulb itself.
func loopTargets(port int) func() ([]bcastTarget, error) {
	return func() ([]bcastTarget, error) {
		return []bcastTarget{{local: loopback, dst: loopback}}, nil
	}
}

func TestUDPDiscoverer(t *testing.T) {
	b := newUDPBulb(t, func(req map[string]any) map[string]any {
		switch req["method"] {
		case "registration":
			return map[string]any{"method": "registration", "env": "pro", "result": map[string]any{"mac": "A8BB50AABBCC", "success": true}}
		case "getSystemConfig":
			return map[string]any{"method": "getSystemConfig", "result": map[string]any{"mac": "a8bb50aabbcc", "moduleName": "ESP01_SHRGB_03"}}
		}
		return nil
	})
	d := udpDiscoverer{port: b.port, targets: loopTargets(b.port), window: 600 * time.Millisecond, interval: 100 * time.Millisecond}
	found, nets, err := d.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if nets != 1 || len(found) != 1 {
		t.Fatalf("found %+v in %d networks", found, nets)
	}
	f := found[0]
	if f.MAC != "a8:bb:50:aa:bb:cc" || f.IP != loopback || f.Module != "ESP01_SHRGB_03" {
		t.Errorf("found = %+v", f)
	}
}

func TestUDPDiscovererIgnoresGarbageAndPublicSources(t *testing.T) {
	b := newUDPBulb(t, func(req map[string]any) map[string]any {
		return map[string]any{"method": req["method"], "result": map[string]any{"mac": "not-a-mac"}}
	})
	d := udpDiscoverer{port: b.port, targets: loopTargets(b.port), window: 300 * time.Millisecond, interval: 100 * time.Millisecond}
	found, _, _ := d.discover(context.Background())
	if len(found) != 0 {
		t.Errorf("found %+v", found)
	}
}

func TestUDPDiscovererNothingThere(t *testing.T) {
	d := udpDiscoverer{port: closedUDPPort(t), targets: loopTargets(0), window: 300 * time.Millisecond, interval: 100 * time.Millisecond}
	found, nets, err := d.discover(context.Background())
	if err != nil || len(found) != 0 || nets != 1 {
		t.Errorf("found %+v, %d, %v", found, nets, err)
	}
}

func closedUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	p := c.LocalAddr().(*net.UDPAddr).Port
	c.Close()
	return p
}
