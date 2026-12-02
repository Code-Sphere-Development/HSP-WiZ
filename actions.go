package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const (
	maxNameLen  = 64
	scanTimeout = 12 * time.Second
)

func (h *handler) Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	var (
		res any
		err error
	)
	switch action {
	case "list":
		res = h.actionList()
	case "scan":
		res, err = h.actionScan(ctx)
	case "add":
		res, err = h.actionAdd(ctx, payload)
	case "add_all":
		res, err = h.actionAddAll(ctx, payload)
	case "remove":
		res, err = h.actionRemove(payload)
	default:
		return nil, pluginsdk.Errorf("unknown_action", "unknown action %q", action)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

type deviceInfo struct {
	MAC    string `json:"mac"`
	IP     string `json:"ip"`
	Name   string `json:"name"`
	Module string `json:"module"`
	Kind   string `json:"kind"`
	Online *bool  `json:"online"`
}

func kindOf(f features) string {
	if f.plug {
		return "plug"
	}
	return "light"
}

// byName orders by name (case-insensitive), then by the second key.
func byName(aName, bName, aKey, bKey string) int {
	if c := strings.Compare(strings.ToLower(aName), strings.ToLower(bName)); c != 0 {
		return c
	}
	return strings.Compare(aKey, bKey)
}

func (h *handler) actionList() any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]deviceInfo, 0, len(h.entries))
	for _, e := range h.entries {
		di := deviceInfo{MAC: e.spec.MAC, IP: e.spec.IP, Name: e.spec.Name, Module: e.spec.Module, Kind: kindOf(e.spec.feat())}
		if e.known {
			on := e.online
			di.Online = &on
		}
		out = append(out, di)
	}
	slices.SortFunc(out, func(a, b deviceInfo) int { return byName(a.Name, b.Name, a.MAC, b.MAC) })
	return map[string]any{"devices": out}
}

type foundInfo struct {
	MAC    string `json:"mac"`
	IP     string `json:"ip"`
	Name   string `json:"name"`
	Module string `json:"module"`
	Kind   string `json:"kind"`
	Added  bool   `json:"added"`
}

// defaultName is "WiZ light dd:ee:ff": the kind and the last three bytes of
// the MAC address.
func (h *handler) defaultName(mac string, f features) string {
	key := "default_light"
	if f.plug {
		key = "default_plug"
	}
	h.mu.Lock()
	loc := h.locale
	h.mu.Unlock()
	tail := mac
	if len(mac) >= 8 {
		tail = mac[len(mac)-8:]
	}
	return text(loc, key) + " " + tail
}

func (h *handler) actionScan(ctx context.Context) (any, error) {
	if !h.scanning.CompareAndSwap(false, true) {
		return nil, pluginsdk.Errorf("busy", "a search is already running")
	}
	defer h.scanning.Store(false)
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	found, nets, err := h.discoverer().discover(ctx)
	if err != nil && len(found) == 0 && ctx.Err() == nil {
		return nil, pluginsdk.Errorf("scan_failed", "network search failed: %v", err)
	}
	if nets == 0 && len(found) == 0 {
		return nil, pluginsdk.Errorf("no_network", "no private network found to search")
	}
	// Broadcast replies of the app's probe carry no module name: ask those
	// devices directly (bounded).
	var wg sync.WaitGroup
	sem := make(chan struct{}, pollParallel)
	for i := range found {
		if found[i].Module != "" {
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			if c, err := getSystemConfig(ctx, h.transport(), found[i].IP); err == nil {
				found[i].Module = c.ModuleName
			}
		}()
	}
	wg.Wait()
	h.updateAddresses(ctx, found) // a known device that moved is found again here
	h.mu.Lock()
	out := make([]foundInfo, 0, len(found))
	for _, b := range found {
		f := features{plug: strings.Contains(strings.ToUpper(b.Module), "SOCKET")}
		_, added := h.entries[(deviceSpec{MAC: b.MAC}).id()]
		out = append(out, foundInfo{MAC: b.MAC, IP: b.IP.String(), Module: b.Module, Kind: kindOf(f), Added: added})
	}
	h.mu.Unlock()
	for i := range out {
		out[i].Name = h.defaultName(out[i].MAC, features{plug: out[i].Kind == "plug"})
	}
	slices.SortFunc(out, func(a, b foundInfo) int { return byName(a.Name, b.Name, a.IP, b.IP) })
	return map[string]any{"found": out, "networks": nets}, nil
}

type addPayload struct {
	MAC  string `json:"mac"`
	IP   string `json:"ip"`
	Name string `json:"name"`
}

func validName(s string) error {
	if len([]rune(s)) > maxNameLen {
		return errors.New("name too long")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return errors.New("name has control characters")
		}
	}
	return nil
}

func (h *handler) actionAdd(ctx context.Context, payload json.RawMessage) (any, error) {
	var p addPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, pluginsdk.Errorf("invalid_args", "payload is not valid")
	}
	spec, err := h.addDevice(ctx, p)
	if err != nil {
		return nil, err
	}
	return deviceInfo{MAC: spec.MAC, IP: spec.IP, Name: spec.Name, Module: spec.Module, Kind: kindOf(spec.feat())}, nil
}

// addDevice contacts the device, stores and reports it. With a MAC but no
// IP the network is searched.
func (h *handler) addDevice(ctx context.Context, p addPayload) (deviceSpec, error) {
	name := strings.TrimSpace(p.Name)
	if err := validName(name); err != nil {
		return deviceSpec{}, pluginsdk.Errorf("invalid_name", "%v", err)
	}
	want := ""
	if strings.TrimSpace(p.MAC) != "" {
		if want = normalizeMAC(p.MAC); want == "" {
			return deviceSpec{}, pluginsdk.Errorf("invalid_mac", "not a MAC address")
		}
	}
	var ip netip.Addr
	switch {
	case strings.TrimSpace(p.IP) != "":
		var err error
		if ip, err = parseIP(p.IP); err != nil {
			return deviceSpec{}, pluginsdk.Errorf("invalid_ip", "%v", err)
		}
	case want != "":
		sctx, cancel := context.WithTimeout(ctx, scanTimeout)
		found, _, _ := h.discoverer().discover(sctx)
		cancel()
		for _, b := range found {
			if b.MAC == want {
				ip = b.IP
			}
		}
		if !ip.IsValid() {
			return deviceSpec{}, pluginsdk.Errorf("not_found", "no device with this MAC address answered")
		}
	default:
		return deviceSpec{}, pluginsdk.Errorf("invalid_args", "IP or MAC address needed")
	}
	h.mu.Lock()
	full := len(h.entries) >= maxDevices
	h.mu.Unlock()
	if full {
		return deviceSpec{}, pluginsdk.Errorf("too_many", "at most %d devices", maxDevices)
	}

	tr := h.transport()
	sys, err := getSystemConfig(ctx, tr, ip)
	if err != nil {
		return deviceSpec{}, addError(err)
	}
	pl, err := getPilot(ctx, tr, ip)
	if err != nil {
		return deviceSpec{}, addError(err)
	}
	mac := normalizeMAC(sys.Mac)
	if mac == "" {
		mac = normalizeMAC(pl.Mac)
	}
	if mac == "" {
		return deviceSpec{}, pluginsdk.Errorf("device_error", "the device reports no MAC address")
	}
	if want != "" && want != mac {
		return deviceSpec{}, pluginsdk.Errorf("mismatch", "another device answers at this address")
	}
	f := featuresFor(sys.ModuleName, pl)
	spec := deviceSpec{MAC: mac, IP: ip.String(), Name: name, Module: sys.ModuleName, Firmware: sys.FwVersion,
		Plug: f.plug, Color: f.color, Tunable: f.tunable}
	if spec.Module == "" {
		spec.Module = "WiZ" // marks the device as known (it is reported at start)
	}
	if f.tunable {
		spec.KelvinMin, spec.KelvinMax = kelvinRange(ctx, tr, ip)
	}
	if f.plug {
		_, spec.Power = getPower(ctx, tr, ip)
	}
	if spec.Name == "" {
		spec.Name = h.defaultName(mac, f)
	}

	h.mu.Lock()
	if old := h.entries[spec.id()]; old != nil {
		h.mu.Unlock()
		return deviceSpec{}, pluginsdk.Errorf("duplicate", "this device was added already")
	}
	h.entries[spec.id()] = &entry{spec: spec}
	if err := h.persist(); err != nil {
		delete(h.entries, spec.id())
		h.mu.Unlock()
		h.out.Logf("warn", "saving the device list failed: %v", err)
		return deviceSpec{}, pluginsdk.Errorf("save_failed", "the device list could not be saved")
	}
	h.upsert(spec)
	h.mu.Unlock()
	h.poll(ctx, spec.id())
	return spec, nil
}

func addError(err error) error {
	switch {
	case errors.Is(err, errNoReply):
		return pluginsdk.Errorf("unreachable", "the device did not answer")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return pluginsdk.Errorf("device_error", "the device could not be read: %v", err)
}

func (h *handler) actionAddAll(ctx context.Context, payload json.RawMessage) (any, error) {
	var p struct {
		Devices []addPayload `json:"devices"`
	}
	if err := json.Unmarshal(payload, &p); err != nil || len(p.Devices) == 0 || len(p.Devices) > maxDevices {
		return nil, pluginsdk.Errorf("invalid_args", "devices must be a list of 1 to %d entries", maxDevices)
	}
	type failure struct {
		MAC  string `json:"mac"`
		IP   string `json:"ip"`
		Code string `json:"code"`
	}
	added := []deviceInfo{}
	failed := []failure{}
	for _, d := range p.Devices {
		d.Name = "" // each gets its default name
		spec, err := h.addDevice(ctx, d)
		if err != nil {
			var e *pluginsdk.Error
			code := "plugin_error"
			if errors.As(err, &e) {
				code = e.Code
			} else if ctx.Err() != nil {
				return nil, err
			}
			failed = append(failed, failure{MAC: d.MAC, IP: d.IP, Code: code})
			continue
		}
		added = append(added, deviceInfo{MAC: spec.MAC, IP: spec.IP, Name: spec.Name, Module: spec.Module, Kind: kindOf(spec.feat())})
	}
	return map[string]any{"added": added, "failed": failed}, nil
}

func (h *handler) actionRemove(payload json.RawMessage) (any, error) {
	var p struct {
		MAC string `json:"mac"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, pluginsdk.Errorf("invalid_args", "payload is not valid")
	}
	mac := normalizeMAC(p.MAC)
	if mac == "" {
		return nil, pluginsdk.Errorf("invalid_mac", "not a MAC address")
	}
	id := (deviceSpec{MAC: mac}).id()
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[id]
	if e == nil {
		return nil, pluginsdk.Errorf("not_found", "unknown device")
	}
	delete(h.entries, id)
	if err := h.persist(); err != nil {
		h.entries[id] = e
		h.out.Logf("warn", "saving the device list failed: %v", err)
		return nil, pluginsdk.Errorf("save_failed", "the device list could not be saved")
	}
	if err := h.out.RemoveDevice(id); err != nil {
		h.out.Logf("warn", "removing %s failed: %v", e.spec.Name, err)
	}
	return map[string]any{"removed": mac}, nil
}
