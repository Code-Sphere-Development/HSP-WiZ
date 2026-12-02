package main

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// udpBulb is a loopback UDP server that speaks the WiZ API.
type udpBulb struct {
	conn    *net.UDPConn
	port    int
	drop    atomic.Int32 // requests to ignore
	handle  func(req map[string]any) map[string]any
	mu      sync.Mutex
	methods []string
}

func newUDPBulb(t *testing.T, handle func(req map[string]any) map[string]any) *udpBulb {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	b := &udpBulb{conn: c, port: c.LocalAddr().(*net.UDPAddr).Port, handle: handle}
	t.Cleanup(func() { c.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			var req map[string]any
			if json.Unmarshal(buf[:n], &req) != nil {
				continue
			}
			b.mu.Lock()
			b.methods = append(b.methods, req["method"].(string))
			b.mu.Unlock()
			if b.drop.Add(-1) >= 0 {
				continue
			}
			if resp := b.handle(req); resp != nil {
				raw, _ := json.Marshal(resp)
				_, _ = c.WriteToUDP(raw, from)
			}
		}
	}()
	return b
}

var loopback = netip.MustParseAddr("127.0.0.1")

func TestUDPClientGetPilot(t *testing.T) {
	b := newUDPBulb(t, func(req map[string]any) map[string]any {
		return map[string]any{"method": req["method"], "env": "pro", "result": map[string]any{
			"mac": "a8bb50aabbcc", "rssi": -61, "state": true, "sceneId": 0, "temp": 2700, "dimming": 42}}
	})
	c := udpClient{port: b.port, timeout: 300 * time.Millisecond, tries: 2}
	p, err := getPilot(context.Background(), c, loopback)
	if err != nil {
		t.Fatal(err)
	}
	if !p.on() || *p.Dimming != 42 || *p.Temp != 2700 || *p.Rssi != -61 || p.hasRGB() {
		t.Errorf("pilot = %+v", p)
	}
}

func TestUDPClientRetriesAfterLostPacket(t *testing.T) {
	b := newUDPBulb(t, func(req map[string]any) map[string]any {
		return map[string]any{"method": req["method"], "result": map[string]any{"state": false}}
	})
	b.drop.Store(1) // the first request is lost
	c := udpClient{port: b.port, timeout: 200 * time.Millisecond, tries: 3}
	if p, err := getPilot(context.Background(), c, loopback); err != nil || p.on() {
		t.Fatalf("pilot = %+v, %v", p, err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.methods) != 2 {
		t.Errorf("requests = %v, want 2", b.methods)
	}
}

func TestUDPClientNoReplyAndWrongMethod(t *testing.T) {
	b := newUDPBulb(t, func(req map[string]any) map[string]any {
		return map[string]any{"method": "somethingElse", "result": map[string]any{}} // never the asked method
	})
	c := udpClient{port: b.port, timeout: 100 * time.Millisecond, tries: 2}
	_, err := c.call(context.Background(), loopback, "getPilot", nil)
	if err != errNoReply {
		t.Errorf("err = %v, want no reply", err)
	}
}

func TestUDPClientDeviceError(t *testing.T) {
	b := newUDPBulb(t, func(req map[string]any) map[string]any {
		return map[string]any{"method": req["method"], "error": map[string]any{"code": -32601, "message": "Method not found"}}
	})
	c := udpClient{port: b.port, timeout: 200 * time.Millisecond, tries: 1}
	_, e := c.call(context.Background(), loopback, "getPower", nil)
	var de *deviceError
	if !asErr(e, &de) || de.Code != -32601 {
		t.Errorf("err = %v", e)
	}
	if _, ok := getPower(context.Background(), c, loopback); ok {
		t.Error("power reported although the device refused")
	}
}

func TestUDPClientContextCancel(t *testing.T) {
	b := newUDPBulb(t, func(map[string]any) map[string]any { return nil }) // never answers
	c := udpClient{port: b.port, timeout: 5 * time.Second, tries: 3}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.call(ctx, loopback, "getPilot", nil)
	if err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("err = %v after %v", err, time.Since(start))
	}
}

func TestUDPClientSetPilotAndRequestShape(t *testing.T) {
	reqs := make(chan map[string]any, 1)
	b := newUDPBulb(t, func(req map[string]any) map[string]any {
		reqs <- req
		return map[string]any{"method": "setPilot", "result": map[string]any{"success": true}}
	})
	c := udpClient{port: b.port, timeout: 200 * time.Millisecond, tries: 1}
	if err := setPilot(context.Background(), c, loopback, map[string]any{"state": true, "dimming": 30}); err != nil {
		t.Fatal(err)
	}
	got := <-reqs
	params := got["params"].(map[string]any)
	if got["method"] != "setPilot" || params["dimming"] != float64(30) || params["state"] != true {
		t.Errorf("request = %v", got)
	}
}

func TestSetPilotNotConfirmed(t *testing.T) {
	n := newNet()
	n.put("10.0.0.2", newBulb("a8bb50000001", "ESP01_SHRGB_03"))
	// A transport answering success:false.
	err := setPilot(context.Background(), failSet{}, netip.MustParseAddr("10.0.0.2"), map[string]any{"state": true})
	if err == nil {
		t.Error("an unconfirmed setPilot must fail")
	}
}

type failSet struct{}

func (failSet) call(context.Context, netip.Addr, string, any) (json.RawMessage, error) {
	return json.RawMessage(`{"success":false}`), nil
}

func TestKelvinRange(t *testing.T) {
	cases := []struct {
		name           string
		cct, ext       []int
		noModel        bool
		wantLo, wantHi int
	}{
		{"cct range", []int{2200, 2700, 4800, 6500}, nil, false, 2200, 6500},
		{"warm bulb", []int{2700, 2700, 4800, 4800}, nil, false, 2700, 4800},
		{"unsorted", []int{6500, 2200}, nil, false, 2200, 6500},
		{"too narrow", []int{3000}, nil, false, defaultKMin, defaultKMax},
		{"nonsense", []int{0, 99999}, nil, false, defaultKMin, defaultKMax},
		{"no model config", nil, nil, true, defaultKMin, defaultKMax},
	}
	for _, c := range cases {
		n := newNet()
		b := n.put("10.0.0.2", newBulb("a8bb50000001", "ESP01_SHTW_01"))
		b.cct, b.noModel = c.cct, c.noModel
		lo, hi := kelvinRange(context.Background(), n, netip.MustParseAddr("10.0.0.2"))
		if lo != c.wantLo || hi != c.wantHi {
			t.Errorf("%s: %d-%d, want %d-%d", c.name, lo, hi, c.wantLo, c.wantHi)
		}
	}
}

func TestFeaturesFor(t *testing.T) {
	rgb, temp := 255, 2700
	cases := []struct {
		module string
		p      pilot
		want   features
	}{
		{"ESP01_SHRGB_03", pilot{}, features{color: true, tunable: true}},
		{"ESP56_SHTW3_01", pilot{}, features{tunable: true}},
		{"ESP01_SHDW_01", pilot{}, features{}},
		{"ESP10_SOCKET_06", pilot{}, features{plug: true}},
		{"esp25_socket_01", pilot{}, features{plug: true}},
		{"", pilot{R: &rgb, G: &rgb, B: &rgb, Temp: &temp}, features{color: true, tunable: true}},
		{"ESP03_FANDIMS_31", pilot{Temp: &temp}, features{tunable: true}},
		{"ESP03_FANDIMS_31", pilot{}, features{}},
	}
	for _, c := range cases {
		if got := featuresFor(c.module, c.p); got != c.want {
			t.Errorf("featuresFor(%q) = %+v, want %+v", c.module, got, c.want)
		}
	}
}

func TestNormalizeMAC(t *testing.T) {
	cases := map[string]string{
		"a8bb50AABBCC":        "a8:bb:50:aa:bb:cc",
		"A8:BB:50:AA:BB:CC":   "a8:bb:50:aa:bb:cc",
		" a8-bb-50-aa-bb-cc ": "a8:bb:50:aa:bb:cc",
		"":                    "",
		"a8bb50aabb":          "",
		"zzbb50aabbcc":        "",
		"000000000000":        "",
		"ffffffffffff":        "",
	}
	for in, want := range cases {
		if got := normalizeMAC(in); got != want {
			t.Errorf("normalizeMAC(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseIP(t *testing.T) {
	ok := []string{"192.168.1.20", "10.1.2.3", "172.16.0.9", "127.0.0.1", " 192.168.0.5 ", "::ffff:192.168.1.1"}
	bad := []string{"", "8.8.8.8", "169.254.1.1", "224.0.0.1", "0.0.0.0", "fe80::1", "::1", "192.168.1", "wiz.local", "172.32.0.1"}
	for _, s := range ok {
		if _, err := parseIP(s); err != nil {
			t.Errorf("parseIP(%q): %v", s, err)
		}
	}
	for _, s := range bad {
		if _, err := parseIP(s); err == nil {
			t.Errorf("parseIP(%q) accepted", s)
		}
	}
}
