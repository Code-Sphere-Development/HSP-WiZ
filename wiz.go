package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"
)

// wizPort is the UDP port of the local WiZ API.
const wizPort = 38899

const (
	maxReply     = 4096 // bytes of one reply that are read
	callTimeout  = 700 * time.Millisecond
	callTries    = 3
	defaultKMin  = 2200 // used when the bulb does not tell its range
	defaultKMax  = 6500
	lowestKelvin = 1000
	highestKelv  = 10000
)

// transport sends one request of the WiZ UDP API to a device and returns the
// "result" of the reply. It is the seam the tests replace.
type transport interface {
	call(ctx context.Context, ip netip.Addr, method string, params any) (json.RawMessage, error)
}

// errNoReply says the device did not answer in time.
var errNoReply = errors.New("no reply")

// deviceError is an error the device itself reported ("error" in the reply).
type deviceError struct {
	Code    int
	Message string
}

func (e *deviceError) Error() string { return fmt.Sprintf("device error %d: %s", e.Code, e.Message) }

type reply struct {
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// udpClient talks to devices over UDP. Every request opens its own connected
// socket, so replies from other hosts are dropped by the system. A deadline
// bounds each try; UDP is lossy, so a request is repeated a few times.
type udpClient struct {
	port    int           // 0: wizPort
	timeout time.Duration // per try, 0: callTimeout
	tries   int           // 0: callTries
}

func (c udpClient) call(ctx context.Context, ip netip.Addr, method string, params any) (json.RawMessage, error) {
	port, timeout, tries := c.port, c.timeout, c.tries
	if port == 0 {
		port = wizPort
	}
	if timeout == 0 {
		timeout = callTimeout
	}
	if tries == 0 {
		tries = callTries
	}
	if params == nil {
		params = map[string]any{}
	}
	req, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip.Unmap(), uint16(port))))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	buf := make([]byte, maxReply)
	for try := 0; try < tries; try++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		deadline := time.Now().Add(timeout)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		_ = conn.SetDeadline(deadline)
		if _, err := conn.Write(req); err != nil {
			return nil, err
		}
		for {
			n, err := conn.Read(buf)
			if err != nil {
				if errors.Is(err, os.ErrDeadlineExceeded) {
					break // next try
				}
				return nil, err
			}
			var r reply
			if json.Unmarshal(buf[:n], &r) != nil || r.Method != method {
				continue // not the answer to this request
			}
			if r.Error != nil {
				return nil, &deviceError{Code: r.Error.Code, Message: r.Error.Message}
			}
			return r.Result, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errNoReply
}

// pilot is the state of a device (getPilot). Pointers tell absent from zero.
type pilot struct {
	Mac     string `json:"mac"`
	Rssi    *int   `json:"rssi"`
	State   *bool  `json:"state"`
	SceneID *int   `json:"sceneId"`
	Temp    *int   `json:"temp"`
	Dimming *int   `json:"dimming"`
	R       *int   `json:"r"`
	G       *int   `json:"g"`
	B       *int   `json:"b"`
}

func (p pilot) on() bool { return p.State != nil && *p.State }

func (p pilot) hasRGB() bool { return p.R != nil && p.G != nil && p.B != nil }

func (p pilot) rgbSum() int {
	if !p.hasRGB() {
		return 0
	}
	return *p.R + *p.G + *p.B
}

func getPilot(ctx context.Context, t transport, ip netip.Addr) (pilot, error) {
	raw, err := t.call(ctx, ip, "getPilot", nil)
	if err != nil {
		return pilot{}, err
	}
	var p pilot
	if err := json.Unmarshal(raw, &p); err != nil {
		return pilot{}, fmt.Errorf("unreadable getPilot reply: %w", err)
	}
	return p, nil
}

// sysConfig is what getSystemConfig tells about a device.
type sysConfig struct {
	Mac        string `json:"mac"`
	ModuleName string `json:"moduleName"`
	FwVersion  string `json:"fwVersion"`
}

func getSystemConfig(ctx context.Context, t transport, ip netip.Addr) (sysConfig, error) {
	raw, err := t.call(ctx, ip, "getSystemConfig", nil)
	if err != nil {
		return sysConfig{}, err
	}
	var c sysConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return sysConfig{}, fmt.Errorf("unreadable getSystemConfig reply: %w", err)
	}
	return c, nil
}

// kelvinRange returns the colour temperature range of a bulb from
// getModelConfig (cctRange, else extRange), or the default if it is unknown.
func kelvinRange(ctx context.Context, t transport, ip netip.Addr) (lo, hi int) {
	raw, err := t.call(ctx, ip, "getModelConfig", nil)
	if err != nil {
		return defaultKMin, defaultKMax
	}
	var m struct {
		CCTRange []int `json:"cctRange"`
		ExtRange []int `json:"extRange"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return defaultKMin, defaultKMax
	}
	for _, r := range [][]int{m.CCTRange, m.ExtRange} {
		lo, hi, ok := rangeOf(r)
		if ok {
			return lo, hi
		}
	}
	return defaultKMin, defaultKMax
}

func rangeOf(v []int) (lo, hi int, ok bool) {
	if len(v) < 2 {
		return 0, 0, false
	}
	lo, hi = v[0], v[0]
	for _, k := range v {
		lo, hi = min(lo, k), max(hi, k)
	}
	return lo, hi, lo >= lowestKelvin && hi <= highestKelv && lo < hi
}

// getPower reads the power of a smart plug in watts (getPower returns
// milliwatts in "pc"); ok is false if the device does not report it.
func getPower(ctx context.Context, t transport, ip netip.Addr) (watts float64, ok bool) {
	raw, err := t.call(ctx, ip, "getPower", nil)
	if err != nil {
		return 0, false
	}
	var r struct {
		PC *float64 `json:"pc"`
	}
	if json.Unmarshal(raw, &r) != nil || r.PC == nil || *r.PC < 0 {
		return 0, false
	}
	return *r.PC / 1000, true
}

// setPilot changes a device; the reply must say success.
func setPilot(ctx context.Context, t transport, ip netip.Addr, params map[string]any) error {
	raw, err := t.call(ctx, ip, "setPilot", params)
	if err != nil {
		return err
	}
	var r struct {
		Success bool `json:"success"`
	}
	if json.Unmarshal(raw, &r) != nil || !r.Success {
		return &deviceError{Code: 0, Message: "setPilot was not confirmed"}
	}
	return nil
}

// features says what a device can do.
type features struct {
	plug    bool // smart plug: on/off (and power)
	color   bool // RGB
	tunable bool // colour temperature
}

// featuresFor derives the features from the module name ("ESP01_SHRGB_03",
// "ESP10_SOCKET_06", ...) and, if the name says nothing, from the keys the
// device reports in getPilot.
func featuresFor(module string, p pilot) features {
	m := strings.ToUpper(module)
	switch {
	case strings.Contains(m, "SOCKET"):
		return features{plug: true}
	case strings.Contains(m, "RGB"):
		return features{color: true, tunable: true}
	case strings.Contains(m, "TW"):
		return features{tunable: true}
	case strings.Contains(m, "DW"):
		return features{}
	}
	return features{color: p.hasRGB(), tunable: p.Temp != nil}
}

// normalizeMAC returns aa:bb:cc:dd:ee:ff for a MAC with or without
// separators (":" or "-"), or "" if it is none.
func normalizeMAC(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(":", "", "-", "").Replace(s)
	if len(s) != 12 {
		return ""
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return ""
		}
	}
	if s == "000000000000" || s == "ffffffffffff" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < 12; i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(s[i : i+2])
	}
	return b.String()
}

func macID(mac string) string { return strings.ReplaceAll(mac, ":", "") }

// parseIP accepts a private (or loopback) IPv4 address; the plugin talks only
// to devices in the local network.
func parseIP(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return netip.Addr{}, errors.New("not an IP address")
	}
	a = a.Unmap()
	if !a.Is4() || !(a.IsPrivate() || a.IsLoopback()) {
		return netip.Addr{}, errors.New("not a private IPv4 address")
	}
	return a, nil
}
