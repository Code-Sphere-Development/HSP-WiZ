package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

type stateRec struct {
	avail  pluginsdk.Availability
	reason string
	rep    map[string]any
}

type fakeSink struct {
	mu      sync.Mutex
	devices map[string]pluginsdk.Device
	removes []string
	states  map[string]stateRec
	logs    []string
}

func newSink() *fakeSink {
	return &fakeSink{devices: map[string]pluginsdk.Device{}, states: map[string]stateRec{}}
}

func (s *fakeSink) UpsertDevice(d pluginsdk.Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devices[d.ExternalID] = d
	return nil
}

func (s *fakeSink) RemoveDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, id)
	s.removes = append(s.removes, id)
	return nil
}

func (s *fakeSink) State(id string, a pluginsdk.Availability, rep any) error {
	return s.StateWithReason(id, a, "", rep)
}

func (s *fakeSink) StateWithReason(id string, a pluginsdk.Availability, reason string, rep any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := stateRec{avail: a, reason: reason}
	if rep != nil {
		b, _ := json.Marshal(rep)
		_ = json.Unmarshal(b, &r.rep)
	}
	s.states[id] = r
	return nil
}

func (s *fakeSink) Logf(level, format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, level+": "+fmt.Sprintf(format, args...))
}

func (s *fakeSink) state(id string) stateRec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.states[id]
}

func (s *fakeSink) logged(level string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, l := range s.logs {
		if strings.HasPrefix(l, level+":") {
			out = append(out, l)
		}
	}
	return out
}

// fakeBulb is a device behind the fake transport.
type fakeBulb struct {
	mac, module string
	down        bool
	cct         []int // cctRange for getModelConfig; nil: the call fails
	power       *float64
	pilot       map[string]any
	sets        []map[string]any
	noModel     bool
}

func newBulb(mac, module string) *fakeBulb {
	return &fakeBulb{mac: mac, module: module, cct: []int{2200, 2700, 4800, 6500},
		pilot: map[string]any{"mac": mac, "rssi": -55, "state": true, "sceneId": 0, "dimming": 80, "temp": 2700}}
}

// fakeNet is the transport of the handler tests: bulbs by IP.
type fakeNet struct {
	mu    sync.Mutex
	bulbs map[string]*fakeBulb
	calls []string
}

func newNet() *fakeNet { return &fakeNet{bulbs: map[string]*fakeBulb{}} }

func (n *fakeNet) put(ip string, b *fakeBulb) *fakeBulb {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.bulbs[ip] = b
	return b
}

func (n *fakeNet) move(from, to string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.bulbs[to] = n.bulbs[from]
	delete(n.bulbs, from)
}

func (n *fakeNet) bulb(ip string) *fakeBulb {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.bulbs[ip]
}

func (n *fakeNet) call(_ context.Context, ip netip.Addr, method string, params any) (json.RawMessage, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, ip.String()+" "+method)
	b := n.bulbs[ip.String()]
	if b == nil || b.down {
		return nil, errNoReply
	}
	enc := func(v any) (json.RawMessage, error) { raw, err := json.Marshal(v); return raw, err }
	switch method {
	case "getPilot":
		return enc(b.pilot)
	case "getSystemConfig":
		return enc(map[string]any{"mac": b.mac, "moduleName": b.module, "fwVersion": "1.25.0"})
	case "getModelConfig":
		if b.noModel {
			return nil, &deviceError{Code: -32601, Message: "Method not found"}
		}
		return enc(map[string]any{"cctRange": b.cct})
	case "getPower":
		if b.power == nil {
			return nil, &deviceError{Code: -32601, Message: "Method not found"}
		}
		return enc(map[string]any{"pc": *b.power})
	case "setPilot":
		p, _ := params.(map[string]any)
		cp := map[string]any{}
		for k, v := range p {
			cp[k] = v
			b.pilot[k] = v
		}
		if _, ok := p["temp"]; ok {
			delete(b.pilot, "r")
			delete(b.pilot, "g")
			delete(b.pilot, "b")
		}
		if _, ok := p["r"]; ok {
			delete(b.pilot, "temp")
		}
		if _, ok := p["sceneId"]; !ok && (p["temp"] != nil || p["r"] != nil) {
			b.pilot["sceneId"] = 0
		}
		b.sets = append(b.sets, cp)
		return enc(map[string]any{"success": true})
	}
	return nil, &deviceError{Code: -32601, Message: "Method not found"}
}

func (n *fakeNet) count(suffix string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := 0
	for _, s := range n.calls {
		if strings.HasSuffix(s, suffix) {
			c++
		}
	}
	return c
}

// fakeDisc is a discoverer with a fixed answer.
type fakeDisc struct {
	mu    sync.Mutex
	found []foundBulb
	nets  int
	runs  int
}

func (d *fakeDisc) discover(context.Context) ([]foundBulb, int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.runs++
	return append([]foundBulb(nil), d.found...), d.nets, nil
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type testHandler struct {
	*handler
	out   *fakeSink
	net   *fakeNet
	disc  *fakeDisc
	clock *fakeClock
	dir   string
}

func start(t *testing.T, locale string) *testHandler {
	t.Helper()
	return startIn(t, locale, t.TempDir())
}

func startIn(t *testing.T, locale, dir string) *testHandler {
	t.Helper()
	th := &testHandler{handler: &handler{}, out: newSink(), net: newNet(), disc: &fakeDisc{nets: 1}, dir: dir,
		clock: &fakeClock{t: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}}
	th.handler.locale, th.handler.dataDir, th.handler.manual = locale, dir, true
	th.handler.tr, th.handler.disc, th.handler.now = th.net, th.disc, th.clock.Now
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := th.handler.start(ctx, th.out, nil); err != nil {
		t.Fatal(err)
	}
	return th
}

func (th *testHandler) action(t *testing.T, name string, payload any) (map[string]any, error) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	res, err := th.handler.Action(context.Background(), name, raw)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(res, &m); err != nil {
		t.Fatal(err)
	}
	return m, nil
}

func errCode(err error) string {
	var e *pluginsdk.Error
	if asErr(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return "other:" + err.Error()
}

func asErr[T error](err error, target *T) bool {
	for err != nil {
		if e, ok := err.(T); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
