// Command plugin-wiz controls WiZ lights and smart plugs over the local UDP
// API (port 38899, see plugin/plugin.yaml).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const (
	pollParallel = 8               // devices polled at the same time
	refindAfter  = 3               // failed polls before the device is searched for by MAC
	refindEvery  = 2 * time.Minute // at most one such search per this time
	maxDevices   = 100
)

// sink is what the handler reports to (the SDK client).
type sink interface {
	UpsertDevice(pluginsdk.Device) error
	RemoveDevice(extID string) error
	State(extCapID string, avail pluginsdk.Availability, reported any) error
	StateWithReason(extCapID string, avail pluginsdk.Availability, reason string, reported any) error
	Logf(level, format string, args ...any)
}

// entry is an added device with what is known about it.
type entry struct {
	spec     deviceSpec
	known    bool // a poll has finished
	online   bool
	mismatch bool // another device answers at the address
	fails    int  // failed polls in a row
}

type handler struct {
	mu      sync.Mutex
	out     sink
	ctx     context.Context
	locale  string
	cfg     config
	dataDir string
	entries map[string]*entry // by device ID

	scanning   atomic.Bool
	lastRefind time.Time
	kick       chan struct{} // wakes the loop

	// Seams (zero values select the real ones).
	tr     transport
	disc   discoverer
	now    func() time.Time
	manual bool // no loop: tests call pollAll themselves
}

func main() { pluginsdk.Run("wiz", &handler{}) }

func (h *handler) transport() transport {
	if h.tr != nil {
		return h.tr
	}
	return udpClient{}
}

func (h *handler) discoverer() discoverer {
	if h.disc != nil {
		return h.disc
	}
	return udpDiscoverer{}
}

func (h *handler) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, raw json.RawMessage) error {
	h.mu.Lock()
	h.locale = c.Locale()
	if h.dataDir == "" {
		h.dataDir = os.Getenv(pluginsdk.EnvData)
	}
	h.mu.Unlock()
	return h.start(ctx, c, raw)
}

// start returns at once; the first poll happens in the loop.
func (h *handler) start(ctx context.Context, out sink, raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		out.Logf("warn", "WiZ plugin configuration invalid, using the defaults: %v", err)
		cfg = config{PollSeconds: defaultPollSeconds}
	}
	specs, skipped, lerr := store{h.dataDir}.load()
	if lerr != nil {
		out.Logf("warn", "reading the added devices failed: %v", lerr)
	}
	for _, s := range skipped {
		out.Logf("warn", "skipped a stored device, %s", s)
	}
	h.mu.Lock()
	h.out, h.ctx, h.cfg = out, ctx, cfg
	h.entries = map[string]*entry{}
	h.kick = make(chan struct{}, 1)
	for _, s := range specs {
		h.entries[s.id()] = &entry{spec: s}
		if s.Module != "" {
			h.upsert(s)
		}
	}
	h.mu.Unlock()
	if !h.manual {
		go h.loop(ctx)
	}
	return nil
}

// ConfigChanged applies a new configuration live. An invalid one is
// rejected and the running configuration stays.
func (h *handler) ConfigChanged(_ context.Context, raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	h.poke()
	return nil
}

// poke wakes the loop for an immediate poll.
func (h *handler) poke() {
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

// upsert reports a device (the caller holds h.mu).
func (h *handler) upsert(s deviceSpec) {
	if err := h.out.UpsertDevice(h.device(s)); err != nil {
		h.out.Logf("warn", "reporting %s failed: %v", s.Name, err)
	}
}

func capID(s deviceSpec, key string) string { return s.id() + "/" + key }

// device builds the device with all capabilities.
func (h *handler) device(s deviceSpec) pluginsdk.Device {
	f := s.feat()
	d := pluginsdk.Device{ExternalID: s.id(), Name: s.Name, Manufacturer: "WiZ", Model: s.Module,
		Identifiers: []pluginsdk.Identifier{{Kind: "mac", Value: s.MAC}, {Kind: "ip", Value: s.IP}}}
	loc := h.locale
	rssi := pluginsdk.Capability{ExternalID: capID(s, "rssi"), Key: "rssi", Name: text(loc, "rssi"),
		Type: pluginsdk.TypeSensor, Diagnostic: true, Attributes: map[string]any{"unit": "dBm"}}
	if f.plug {
		d.Capabilities = []pluginsdk.Capability{{ExternalID: capID(s, "switch"), Key: "switch", Name: text(loc, "switch"),
			Type: pluginsdk.TypeSwitch, DisplayHint: "outlet", ConfirmsState: true}}
		if s.Power {
			d.Capabilities = append(d.Capabilities, pluginsdk.Capability{ExternalID: capID(s, "power"), Key: "power",
				Name: text(loc, "power"), Type: pluginsdk.TypeSensor, Attributes: map[string]any{"unit": "W"}})
		}
		d.Capabilities = append(d.Capabilities, rssi)
		return d
	}
	attrs := map[string]any{}
	if f.tunable {
		lo, hi := s.KelvinMin, s.KelvinMax
		if lo == 0 || hi == 0 {
			lo, hi = defaultKMin, defaultKMax
		}
		attrs["min_kelvin"], attrs["max_kelvin"] = lo, hi
	}
	attrs["supports_color"] = f.color
	d.Capabilities = []pluginsdk.Capability{
		{ExternalID: capID(s, "light"), Key: "light", Name: text(loc, "light"), Type: pluginsdk.TypeLight,
			DisplayHint: "light", ConfirmsState: true, Attributes: attrs},
		{ExternalID: capID(s, "scene"), Key: "scene", Name: text(loc, "scene"), Type: pluginsdk.TypeSelect,
			ConfirmsState: true, Attributes: map[string]any{"options": sceneOptions(f), "value_labels": sceneLabels(loc)}},
		rssi,
	}
	return d
}

func hexColor(p pilot) string {
	return fmt.Sprintf("#%02x%02x%02x", clamp8(*p.R), clamp8(*p.G), clamp8(*p.B))
}

func clamp8(v int) int { return max(0, min(255, v)) }

// report sends the states of a reachable device (the caller holds h.mu).
func (h *handler) report(s deviceSpec, p pilot, watts float64, hasWatts bool) {
	f := s.feat()
	send := func(key string, rep any) {
		if err := h.out.State(capID(s, key), pluginsdk.Available, rep); err != nil {
			h.out.Logf("warn", "reporting state of %s failed: %v", s.Name, err)
		}
	}
	if f.plug {
		send("switch", map[string]any{"on": p.on()})
		if s.Power && hasWatts {
			send("power", map[string]any{"value": watts})
		}
	} else {
		rep := map[string]any{"on": p.on()}
		if p.Dimming != nil {
			rep["brightness"] = *p.Dimming
		}
		hasTemp := p.Temp != nil && *p.Temp > 0
		if f.tunable && hasTemp {
			rep["color_temp"] = *p.Temp
		}
		if f.color && !hasTemp && p.rgbSum() > 0 {
			rep["color"] = hexColor(p)
		}
		send("light", rep)
		scene := 0
		if p.SceneID != nil {
			scene = *p.SceneID
		}
		send("scene", map[string]any{"option": fmt.Sprint(scene)})
	}
	if p.Rssi != nil {
		send("rssi", map[string]any{"value": *p.Rssi})
	}
}

// reportOffline marks all capabilities of a device unavailable (the caller
// holds h.mu).
func (h *handler) reportOffline(s deviceSpec, reason string) {
	for _, c := range h.device(s).Capabilities {
		if err := h.out.StateWithReason(c.ExternalID, pluginsdk.Unavailable, reason, nil); err != nil {
			h.out.Logf("warn", "reporting state of %s failed: %v", s.Name, err)
		}
	}
}

// poll reads one device and reports it.
func (h *handler) poll(ctx context.Context, id string) {
	h.mu.Lock()
	e := h.entries[id]
	if e == nil {
		h.mu.Unlock()
		return
	}
	spec := e.spec
	h.mu.Unlock()

	var (
		hasWatts bool
		watts    float64
		mismatch bool
	)
	p, err := getPilot(ctx, h.transport(), spec.addr())
	if err == nil {
		if mac := normalizeMAC(p.Mac); mac != "" && mac != spec.MAC {
			err, mismatch = errors.New("another device answers at this address"), true
		}
	}
	if err == nil && spec.Plug && spec.Power {
		watts, hasWatts = getPower(ctx, h.transport(), spec.addr())
	}
	if ctx.Err() != nil {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries[id] != e {
		return // removed meanwhile
	}
	if err != nil {
		e.fails++
		if e.online || !e.known || e.mismatch != mismatch {
			reason := pluginsdk.ReasonNoResponse
			if mismatch {
				reason = "other_device"
			}
			h.out.Logf("warn", "%s (%s, %s) is not reachable: %v", e.spec.Name, e.spec.MAC, e.spec.IP, err)
			h.reportOffline(e.spec, reason)
		}
		e.known, e.online, e.mismatch = true, false, mismatch
		return
	}
	if e.known && !e.online {
		h.out.Logf("info", "%s (%s) is reachable again", e.spec.Name, e.spec.MAC)
	}
	e.known, e.online, e.mismatch, e.fails = true, true, false, 0
	h.report(e.spec, p, watts, hasWatts)
}

// loop polls until ctx ends.
func (h *handler) loop(ctx context.Context) {
	h.pollAll(ctx)
	for {
		h.mu.Lock()
		every := h.cfg.interval()
		h.mu.Unlock()
		t := time.NewTimer(every)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-h.kick:
			t.Stop()
		case <-t.C:
		}
		h.pollAll(ctx)
	}
}

// pollAll polls every device (at most pollParallel at the same time) and,
// if devices stay silent, searches for them by MAC address.
func (h *handler) pollAll(ctx context.Context) {
	h.mu.Lock()
	ids := make([]string, 0, len(h.entries))
	for id := range h.entries {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	slices.Sort(ids)
	var wg sync.WaitGroup
	sem := make(chan struct{}, pollParallel)
	for _, id := range ids {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			h.poll(ctx, id)
		}()
	}
	wg.Wait()
	h.maybeRefind(ctx)
}

// maybeRefind searches the network for devices that have not answered for
// refindAfter polls, because a new DHCP lease may have changed their IP.
func (h *handler) maybeRefind(ctx context.Context) {
	h.mu.Lock()
	lost := false
	for _, e := range h.entries {
		if e.fails >= refindAfter {
			lost = true
		}
	}
	now := h.clock()
	if !lost || now.Sub(h.lastRefind) < refindEvery {
		h.mu.Unlock()
		return
	}
	h.lastRefind = now
	h.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	found, _, _ := h.discoverer().discover(cctx)
	h.updateAddresses(ctx, found)
}

// updateAddresses applies the addresses of found devices to added devices
// whose IP changed, stores them and polls them at once. It returns the IDs
// of the devices that moved.
func (h *handler) updateAddresses(ctx context.Context, found []foundBulb) []string {
	var moved []string
	h.mu.Lock()
	for _, b := range found {
		e := h.entries[(deviceSpec{MAC: b.MAC}).id()]
		if e == nil || e.spec.IP == b.IP.String() {
			continue
		}
		h.out.Logf("info", "%s (%s) has a new IP address", e.spec.Name, e.spec.MAC)
		e.spec.IP = b.IP.String()
		moved = append(moved, e.spec.id())
	}
	if len(moved) > 0 {
		if err := h.persist(); err != nil {
			h.out.Logf("warn", "saving the new IP addresses failed: %v", err)
		}
	}
	h.mu.Unlock()
	for _, id := range moved {
		h.poll(ctx, id)
	}
	return moved
}

// persist writes the list of devices (the caller holds h.mu), sorted by MAC
// so the file does not jump around.
func (h *handler) persist() error {
	specs := make([]deviceSpec, 0, len(h.entries))
	for _, e := range h.entries {
		specs = append(specs, e.spec)
	}
	slices.SortFunc(specs, func(a, b deviceSpec) int { return strings.Compare(a.MAC, b.MAC) })
	return store{h.dataDir}.save(specs)
}

// --- commands ------------------------------------------------------------------

func numArg(args map[string]any, name string) (float64, bool) {
	v, ok := args[name].(float64)
	return v, ok
}

func parseHex(s string) (r, g, b int, ok bool) {
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0, false
	}
	var v [3]int
	for i := range v {
		if _, err := fmt.Sscanf(s[1+2*i:3+2*i], "%02x", &v[i]); err != nil {
			return 0, 0, 0, false
		}
	}
	return v[0], v[1], v[2], true
}

func (h *handler) Command(ctx context.Context, extCapID, name string, args map[string]any) error {
	id, key, _ := strings.Cut(extCapID, "/")
	h.mu.Lock()
	e := h.entries[id]
	var spec deviceSpec
	if e != nil {
		spec = e.spec
	}
	h.mu.Unlock()
	if e == nil {
		return pluginsdk.Errorf("invalid_args", "unknown capability")
	}
	f, ip := spec.feat(), spec.addr()
	params := map[string]any{}
	switch key {
	case "light", "switch":
		if (key == "switch") != f.plug {
			return pluginsdk.Errorf("invalid_args", "unknown capability")
		}
		switch name {
		case "turn_on":
			params["state"] = true
		case "turn_off":
			params["state"] = false
		case "toggle":
			p, err := getPilot(ctx, h.transport(), ip)
			if err != nil {
				return commandError(err)
			}
			params["state"] = !p.on()
		case "set_brightness":
			v, ok := numArg(args, "value")
			if !ok || f.plug || v < 0 || v > 100 {
				return pluginsdk.Errorf("invalid_args", "value must be a number from 0 to 100")
			}
			if v == 0 {
				params["state"] = false
			} else {
				params["state"], params["dimming"] = true, max(10, int(v+0.5)) // the bulbs' lowest level is 10
			}
		case "set_color_temp":
			v, ok := numArg(args, "kelvin")
			if !ok || !f.tunable {
				return pluginsdk.Errorf("invalid_args", "this light has no adjustable colour temperature")
			}
			lo, hi := spec.KelvinMin, spec.KelvinMax
			if lo == 0 || hi == 0 {
				lo, hi = defaultKMin, defaultKMax
			}
			params["state"], params["temp"] = true, max(lo, min(hi, int(v+0.5)))
		case "set_color":
			s, _ := args["rgb"].(string)
			r, g, b, ok := parseHex(s)
			if !ok || !f.color || r+g+b == 0 {
				return pluginsdk.Errorf("invalid_args", "rgb must be a colour like #ff8000 on a colour light")
			}
			params["state"], params["r"], params["g"], params["b"] = true, r, g, b
		default:
			return pluginsdk.Errorf("invalid_args", "unknown command %s", name)
		}
	case "scene":
		var n int
		s, _ := args["option"].(string)
		if name != "select_option" || f.plug {
			return pluginsdk.Errorf("invalid_args", "unknown command %s", name)
		}
		if _, err := fmt.Sscanf(s, "%d", &n); err != nil || fmt.Sprint(n) != s || !validScene(n, f) {
			return pluginsdk.Errorf("invalid_args", "unknown scene")
		}
		params["state"], params["sceneId"] = true, n
	default:
		return pluginsdk.Errorf("invalid_args", "unknown capability")
	}
	if err := setPilot(ctx, h.transport(), ip, params); err != nil {
		return commandError(err)
	}
	h.poll(ctx, id) // report the new state right away
	return nil
}

// commandError turns a transport error into an SDK error with a code.
func commandError(err error) error {
	var de *deviceError
	switch {
	case errors.Is(err, errNoReply):
		return pluginsdk.ErrUnavailable
	case errors.As(err, &de):
		return pluginsdk.Errorf("device_error", "the device refused: %s", de.Message)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return pluginsdk.Errorf("send_failed", "request could not be sent: %v", err)
}

func (h *handler) Snapshot(context.Context, string) ([]byte, string, error) {
	return nil, "", pluginsdk.Errorf("unsupported", "the WiZ plugin has no snapshots")
}

// compile-time checks
var _ pluginsdk.Handler = (*handler)(nil)
