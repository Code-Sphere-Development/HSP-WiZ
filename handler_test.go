package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const (
	macRGB  = "a8:bb:50:00:00:01"
	macPlug = "a8:bb:50:00:00:02"
	macTW   = "a8:bb:50:00:00:03"
)

func rgbBulb() *fakeBulb { return newBulb("a8bb50000001", "ESP01_SHRGB_03") }

func plugBulb(watts float64) *fakeBulb {
	b := newBulb("a8bb50000002", "ESP10_SOCKET_06")
	b.pilot = map[string]any{"mac": "a8bb50000002", "rssi": -70, "state": false}
	b.power = &watts
	return b
}

func capByKey(d pluginsdk.Device, key string) (pluginsdk.Capability, bool) {
	for _, c := range d.Capabilities {
		if c.Key == key {
			return c, true
		}
	}
	return pluginsdk.Capability{}, false
}

func (th *testHandler) mustAdd(t *testing.T, ip string, payload map[string]any) {
	t.Helper()
	payload["ip"] = ip
	if _, err := th.action(t, "add", payload); err != nil {
		t.Fatalf("add %s: %v", ip, err)
	}
}

func TestAddRGBLight(t *testing.T) {
	th := start(t, "de")
	b := rgbBulb()
	b.pilot["r"], b.pilot["g"], b.pilot["b"] = 255, 128, 0
	delete(b.pilot, "temp")
	th.net.put("192.168.1.20", b)
	res, err := th.action(t, "add", map[string]any{"ip": "192.168.1.20"})
	if err != nil {
		t.Fatal(err)
	}
	if res["mac"] != macRGB || res["name"] != "WiZ Lampe 00:00:01" || res["kind"] != "light" {
		t.Errorf("result = %v", res)
	}
	d, ok := th.out.devices["wiz-a8bb50000001"]
	if !ok {
		t.Fatal("device not reported")
	}
	if d.Manufacturer != "WiZ" || d.Model != "ESP01_SHRGB_03" || len(d.Identifiers) != 2 || d.Identifiers[0] != (pluginsdk.Identifier{Kind: "mac", Value: macRGB}) {
		t.Errorf("device = %+v", d)
	}
	light, _ := capByKey(d, "light")
	if light.Type != pluginsdk.TypeLight || light.DisplayHint != "light" || !light.ConfirmsState ||
		light.Attributes["min_kelvin"] != 2200 || light.Attributes["max_kelvin"] != 6500 || light.Attributes["supports_color"] != true {
		t.Errorf("light = %+v", light)
	}
	scene, _ := capByKey(d, "scene")
	if scene.Type != pluginsdk.TypeSelect || len(scene.Attributes["options"].([]string)) != 36 ||
		scene.Attributes["value_labels"].(map[string]string)["3"] != "Sonnenuntergang" {
		t.Errorf("scene = %+v", scene)
	}
	rssi, _ := capByKey(d, "rssi")
	if !rssi.Diagnostic || rssi.Attributes["unit"] != "dBm" || rssi.Type != pluginsdk.TypeSensor {
		t.Errorf("rssi = %+v", rssi)
	}
	if light.Name != "Licht" || scene.Name != "Szene" {
		t.Errorf("names %q %q", light.Name, scene.Name)
	}
	st := th.out.state("wiz-a8bb50000001/light")
	if st.avail != pluginsdk.Available || st.rep["on"] != true || st.rep["brightness"] != float64(80) || st.rep["color"] != "#ff8000" {
		t.Errorf("light state = %+v", st)
	}
	if _, has := st.rep["color_temp"]; has {
		t.Error("color_temp reported in colour mode")
	}
	if s := th.out.state("wiz-a8bb50000001/scene"); s.rep["option"] != "0" {
		t.Errorf("scene state = %+v", s)
	}
	if s := th.out.state("wiz-a8bb50000001/rssi"); s.rep["value"] != float64(-55) {
		t.Errorf("rssi state = %+v", s)
	}
}

func TestAddInEnglishAndTunableWhite(t *testing.T) {
	th := start(t, "en-US")
	b := newBulb("a8bb50000003", "ESP56_SHTW3_01")
	b.cct = []int{2700, 2700, 6500, 6500}
	th.net.put("192.168.1.30", b)
	th.mustAdd(t, "192.168.1.30", map[string]any{})
	d := th.out.devices["wiz-a8bb50000003"]
	if d.Name != "WiZ light 00:00:03" {
		t.Errorf("name = %q", d.Name)
	}
	light, _ := capByKey(d, "light")
	if light.Name != "Light" || light.Attributes["supports_color"] != false || light.Attributes["min_kelvin"] != 2700 {
		t.Errorf("light = %+v", light)
	}
	scene, _ := capByKey(d, "scene")
	if len(scene.Attributes["options"].([]string)) != len(tunableScenes) || scene.Attributes["value_labels"].(map[string]string)["3"] != "Sunset" {
		t.Errorf("scene = %+v", scene)
	}
	st := th.out.state("wiz-a8bb50000003/light")
	if st.rep["color_temp"] != float64(2700) {
		t.Errorf("state = %+v", st)
	}
	if _, has := st.rep["color"]; has {
		t.Error("color reported by a white-only bulb")
	}
}

func TestAddPlugWithPower(t *testing.T) {
	th := start(t, "de")
	th.net.put("192.168.1.21", plugBulb(12345)) // milliwatts
	th.mustAdd(t, "192.168.1.21", map[string]any{"name": "  Kaffeemaschine "})
	d := th.out.devices["wiz-a8bb50000002"]
	if d.Name != "Kaffeemaschine" || len(d.Capabilities) != 3 {
		t.Fatalf("device = %+v", d)
	}
	sw, _ := capByKey(d, "switch")
	if sw.Type != pluginsdk.TypeSwitch || sw.DisplayHint != "outlet" || !sw.ConfirmsState {
		t.Errorf("switch = %+v", sw)
	}
	pw, ok := capByKey(d, "power")
	if !ok || pw.Attributes["unit"] != "W" {
		t.Errorf("power = %+v", pw)
	}
	if s := th.out.state("wiz-a8bb50000002/power"); s.rep["value"] != 12.345 {
		t.Errorf("power state = %+v", s)
	}
	if s := th.out.state("wiz-a8bb50000002/switch"); s.rep["on"] != false {
		t.Errorf("switch state = %+v", s)
	}
}

func TestPlugWithoutPowerHasNoPowerCapability(t *testing.T) {
	th := start(t, "de")
	b := plugBulb(0)
	b.power = nil
	th.net.put("192.168.1.21", b)
	th.mustAdd(t, "192.168.1.21", map[string]any{})
	if _, ok := capByKey(th.out.devices["wiz-a8bb50000002"], "power"); ok {
		t.Error("power capability although the plug does not report it")
	}
	if got := th.net.count("getPower"); got != 1 {
		t.Errorf("getPower called %d times (only the add probe expected)", got)
	}
}

func TestAddByMACSearchesTheNetwork(t *testing.T) {
	th := start(t, "de")
	th.net.put("192.168.1.20", rgbBulb())
	th.disc.found = []foundBulb{{MAC: macRGB, IP: mustAddr("192.168.1.20")}}
	if _, err := th.action(t, "add", map[string]any{"mac": "A8-BB-50-00-00-01"}); err != nil {
		t.Fatal(err)
	}
	if len(th.out.devices) != 1 {
		t.Error("device not added")
	}
	th.disc.found = nil
	_, err := th.action(t, "add", map[string]any{"mac": "a8bb50000009"})
	if errCode(err) != "not_found" {
		t.Errorf("err = %v", err)
	}
}

func TestAddErrors(t *testing.T) {
	th := start(t, "de")
	th.net.put("192.168.1.20", rgbBulb())
	cases := []struct {
		name    string
		payload map[string]any
		code    string
	}{
		{"no ip no mac", map[string]any{}, "invalid_args"},
		{"public ip", map[string]any{"ip": "8.8.8.8"}, "invalid_ip"},
		{"garbage ip", map[string]any{"ip": "wiz"}, "invalid_ip"},
		{"bad mac", map[string]any{"ip": "192.168.1.20", "mac": "xyz"}, "invalid_mac"},
		{"long name", map[string]any{"ip": "192.168.1.20", "name": strings.Repeat("ä", 65)}, "invalid_name"},
		{"control name", map[string]any{"ip": "192.168.1.20", "name": "a\x07b"}, "invalid_name"},
		{"silent device", map[string]any{"ip": "192.168.1.99"}, "unreachable"},
		{"other mac", map[string]any{"ip": "192.168.1.20", "mac": "a8bb50999999"}, "mismatch"},
	}
	for _, c := range cases {
		if _, err := th.action(t, "add", c.payload); errCode(err) != c.code {
			t.Errorf("%s: err = %v, want %s", c.name, err, c.code)
		}
	}
	if len(th.out.devices) != 0 {
		t.Error("a failed add reported a device")
	}
	th.mustAdd(t, "192.168.1.20", map[string]any{})
	if _, err := th.action(t, "add", map[string]any{"ip": "192.168.1.20"}); errCode(err) != "duplicate" {
		t.Errorf("second add: %v", err)
	}
	if _, err := th.handler.Action(context.Background(), "add", []byte("[")); errCode(err) != "invalid_args" {
		t.Errorf("bad payload: %v", err)
	}
	if _, err := th.handler.Action(context.Background(), "nope", nil); errCode(err) != "unknown_action" {
		t.Errorf("unknown action: %v", err)
	}
}

func TestAddLimit(t *testing.T) {
	th := start(t, "de")
	for i := 0; i < maxDevices; i++ {
		s := deviceSpec{MAC: "a8:bb:51:00:00:" + hex2(i), IP: "192.168.1.1"}
		th.entries[s.id()] = &entry{spec: s}
	}
	th.net.put("192.168.1.20", rgbBulb())
	if _, err := th.action(t, "add", map[string]any{"ip": "192.168.1.20"}); errCode(err) != "too_many" {
		t.Errorf("err = %v", err)
	}
}

func hex2(i int) string { return string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16]) }

func TestAddSaveFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	th := startIn(t, "de", filepath.Join(blocker, "sub")) // not a directory: saving fails
	th.net.put("192.168.1.20", rgbBulb())
	if _, err := th.action(t, "add", map[string]any{"ip": "192.168.1.20"}); errCode(err) != "save_failed" {
		t.Errorf("err = %v", err)
	}
	if len(th.entries) != 0 || len(th.out.devices) != 0 {
		t.Error("device kept although it could not be saved")
	}
}

func TestListSortedByNameAndOnline(t *testing.T) {
	th := start(t, "de")
	th.net.put("192.168.1.20", rgbBulb())
	th.net.put("192.168.1.21", plugBulb(1000))
	th.net.put("192.168.1.30", newBulb("a8bb50000003", "ESP56_SHTW3_01"))
	th.mustAdd(t, "192.168.1.20", map[string]any{"name": "zimmer"})
	th.mustAdd(t, "192.168.1.21", map[string]any{"name": "Büro"})
	th.mustAdd(t, "192.168.1.30", map[string]any{"name": "Anbau"})
	th.net.bulb("192.168.1.21").down = true
	th.pollAll(context.Background())
	res, _ := th.action(t, "list", nil)
	list := res["devices"].([]any)
	var names []string
	online := map[string]any{}
	for _, v := range list {
		m := v.(map[string]any)
		names = append(names, m["name"].(string))
		online[m["name"].(string)] = m["online"]
	}
	if strings.Join(names, ",") != "Anbau,Büro,zimmer" {
		t.Errorf("order = %v", names)
	}
	if online["Büro"] != false || online["Anbau"] != true {
		t.Errorf("online = %v", online)
	}
	if list[1].(map[string]any)["kind"] != "plug" {
		t.Errorf("list = %v", list)
	}
}

func TestRemoveAndPersistence(t *testing.T) {
	dir := t.TempDir()
	th := startIn(t, "de", dir)
	th.net.put("192.168.1.20", rgbBulb())
	th.net.put("192.168.1.21", plugBulb(1000))
	th.mustAdd(t, "192.168.1.20", map[string]any{"name": "Sofa"})
	th.mustAdd(t, "192.168.1.21", map[string]any{"name": "Stecker"})
	st, err := os.Stat(filepath.Join(dir, storeFile))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("store file: %v %v", st, err)
	}

	// A restart reports the devices from the store, even before the bulbs answer.
	th2 := startIn(t, "de", dir)
	th2.net.put("192.168.1.20", rgbBulb())
	if len(th2.out.devices) != 2 || th2.out.devices["wiz-a8bb50000001"].Name != "Sofa" {
		t.Fatalf("after restart: %+v", th2.out.devices)
	}
	th2.pollAll(context.Background())
	if th2.out.state("wiz-a8bb50000001/light").avail != pluginsdk.Available {
		t.Error("light not available after the first poll")
	}
	if s := th2.out.state("wiz-a8bb50000002/switch"); s.avail != pluginsdk.Unavailable || s.reason != pluginsdk.ReasonNoResponse {
		t.Errorf("silent plug: %+v", s)
	}

	if _, err := th2.action(t, "remove", map[string]any{"mac": "A8:BB:50:00:00:02"}); err != nil {
		t.Fatal(err)
	}
	if len(th2.out.removes) != 1 || th2.out.removes[0] != "wiz-a8bb50000002" {
		t.Errorf("removes = %v", th2.out.removes)
	}
	if _, err := th2.action(t, "remove", map[string]any{"mac": macPlug}); errCode(err) != "not_found" {
		t.Errorf("second remove: %v", err)
	}
	if _, err := th2.action(t, "remove", map[string]any{"mac": "x"}); errCode(err) != "invalid_mac" {
		t.Errorf("bad mac: %v", err)
	}
	th3 := startIn(t, "de", dir)
	if len(th3.entries) != 1 {
		t.Errorf("after remove and restart: %d entries", len(th3.entries))
	}
}

func TestAddAll(t *testing.T) {
	th := start(t, "de")
	th.net.put("192.168.1.20", rgbBulb())
	th.net.put("192.168.1.21", plugBulb(1000))
	res, err := th.action(t, "add_all", map[string]any{"devices": []map[string]any{
		{"mac": macRGB, "ip": "192.168.1.20", "name": "ignored"},
		{"mac": macPlug, "ip": "192.168.1.21"},
		{"mac": macTW, "ip": "192.168.1.99"},  // does not answer
		{"mac": macRGB, "ip": "192.168.1.20"}, // already added by the first entry
	}})
	if err != nil {
		t.Fatal(err)
	}
	added, failed := res["added"].([]any), res["failed"].([]any)
	if len(added) != 2 || len(failed) != 2 {
		t.Fatalf("added %v failed %v", added, failed)
	}
	if failed[0].(map[string]any)["code"] != "unreachable" || failed[1].(map[string]any)["code"] != "duplicate" {
		t.Errorf("failed = %v", failed)
	}
	if th.out.devices["wiz-a8bb50000001"].Name != "WiZ Lampe 00:00:01" {
		t.Error("add_all must use default names")
	}
	if _, err := th.action(t, "add_all", map[string]any{"devices": []any{}}); errCode(err) != "invalid_args" {
		t.Errorf("empty add_all: %v", err)
	}
}

func TestScan(t *testing.T) {
	th := start(t, "de")
	th.net.put("192.168.1.20", rgbBulb())
	th.net.put("192.168.1.21", plugBulb(1000))
	th.mustAdd(t, "192.168.1.20", map[string]any{})
	th.disc.found = []foundBulb{
		{MAC: macPlug, IP: mustAddr("192.168.1.21")}, // no module: asked directly
		{MAC: macRGB, IP: mustAddr("192.168.1.20"), Module: "ESP01_SHRGB_03"},
	}
	res, err := th.action(t, "scan", nil)
	if err != nil {
		t.Fatal(err)
	}
	found := res["found"].([]any)
	if len(found) != 2 || res["networks"] != float64(1) {
		t.Fatalf("res = %v", res)
	}
	first, second := found[0].(map[string]any), found[1].(map[string]any)
	// sorted by name: "WiZ Lampe …" before "WiZ Steckdose …"
	if first["mac"] != macRGB || first["added"] != true || first["kind"] != "light" ||
		second["mac"] != macPlug || second["added"] != false || second["kind"] != "plug" || second["module"] != "ESP10_SOCKET_06" {
		t.Errorf("found = %v", found)
	}
}

func TestScanErrorsAndBusy(t *testing.T) {
	th := start(t, "de")
	th.disc.nets = 0
	if _, err := th.action(t, "scan", nil); errCode(err) != "no_network" {
		t.Errorf("err = %v", err)
	}
	th.disc.nets = 1
	if res, err := th.action(t, "scan", nil); err != nil || len(res["found"].([]any)) != 0 {
		t.Errorf("empty scan: %v %v", res, err)
	}
	th.scanning.Store(true)
	if _, err := th.action(t, "scan", nil); errCode(err) != "busy" {
		t.Errorf("err = %v", err)
	}
}

func TestScanFindsMovedDevice(t *testing.T) {
	dir := t.TempDir()
	th := startIn(t, "de", dir)
	th.net.put("192.168.1.20", rgbBulb())
	th.mustAdd(t, "192.168.1.20", map[string]any{})
	th.net.move("192.168.1.20", "192.168.1.50")
	th.disc.found = []foundBulb{{MAC: macRGB, IP: mustAddr("192.168.1.50"), Module: "ESP01_SHRGB_03"}}
	if _, err := th.action(t, "scan", nil); err != nil {
		t.Fatal(err)
	}
	if got := th.entries["wiz-a8bb50000001"].spec.IP; got != "192.168.1.50" {
		t.Errorf("ip = %s", got)
	}
	specs, _, _ := store{dir}.load()
	if len(specs) != 1 || specs[0].IP != "192.168.1.50" {
		t.Errorf("stored = %+v", specs)
	}
	if th.out.state("wiz-a8bb50000001/light").avail != pluginsdk.Available {
		t.Error("not polled at the new address")
	}
}

func TestOfflineWarnsOncePerChange(t *testing.T) {
	th := start(t, "de")
	th.net.put("192.168.1.20", rgbBulb())
	th.mustAdd(t, "192.168.1.20", map[string]any{})
	ctx := context.Background()
	th.net.bulb("192.168.1.20").down = true
	for i := 0; i < 3; i++ {
		th.poll(ctx, "wiz-a8bb50000001")
	}
	if n := len(th.out.logged("warn")); n != 1 {
		t.Errorf("%d warnings for 3 failed polls: %v", n, th.out.logged("warn"))
	}
	for _, key := range []string{"light", "scene", "rssi"} {
		if s := th.out.state("wiz-a8bb50000001/" + key); s.avail != pluginsdk.Unavailable || s.reason != pluginsdk.ReasonNoResponse || s.rep != nil {
			t.Errorf("%s: %+v", key, s)
		}
	}
	th.net.bulb("192.168.1.20").down = false
	th.poll(ctx, "wiz-a8bb50000001")
	if len(th.out.logged("info")) != 1 || th.out.state("wiz-a8bb50000001/light").avail != pluginsdk.Available {
		t.Errorf("recovery: %v", th.out.logs)
	}
	th.poll(ctx, "wiz-a8bb50000001")
	if len(th.out.logged("info")) != 1 {
		t.Error("recovery logged twice")
	}
}

func TestOtherDeviceAtAddress(t *testing.T) {
	th := start(t, "de")
	th.net.put("192.168.1.20", rgbBulb())
	th.mustAdd(t, "192.168.1.20", map[string]any{})
	th.net.bulb("192.168.1.20").pilot["mac"] = "a8bb50999999" // the lease went to another bulb
	th.poll(context.Background(), "wiz-a8bb50000001")
	s := th.out.state("wiz-a8bb50000001/light")
	if s.avail != pluginsdk.Unavailable || s.reason != "other_device" {
		t.Errorf("state = %+v", s)
	}
}

func TestRefindByMACAfterIPChange(t *testing.T) {
	dir := t.TempDir()
	th := startIn(t, "de", dir)
	th.net.put("192.168.1.20", rgbBulb())
	th.mustAdd(t, "192.168.1.20", map[string]any{})
	th.net.move("192.168.1.20", "192.168.1.77")
	th.disc.found = []foundBulb{{MAC: macRGB, IP: mustAddr("192.168.1.77")}}
	ctx := context.Background()
	for i := 0; i < refindAfter-1; i++ {
		th.pollAll(ctx)
	}
	if th.disc.runs != 0 {
		t.Fatalf("searched after %d failures", refindAfter-1)
	}
	th.pollAll(ctx) // third failure: now the network is searched
	if th.disc.runs != 1 {
		t.Fatalf("discovery ran %d times", th.disc.runs)
	}
	if th.entries["wiz-a8bb50000001"].spec.IP != "192.168.1.77" || th.out.state("wiz-a8bb50000001/light").avail != pluginsdk.Available {
		t.Errorf("not re-found: %+v", th.entries["wiz-a8bb50000001"].spec)
	}
	specs, _, _ := store{dir}.load()
	if specs[0].IP != "192.168.1.77" {
		t.Errorf("stored ip = %s", specs[0].IP)
	}
	if len(th.out.logged("info")) < 1 {
		t.Error("move not logged")
	}

	// Rate limit: a device that stays silent triggers at most one search per refindEvery.
	th.net.bulb("192.168.1.77").down = true
	for i := 0; i < 5; i++ {
		th.pollAll(ctx)
	}
	if th.disc.runs != 1 {
		t.Errorf("discovery ran %d times within the limit", th.disc.runs)
	}
	th.clock.Add(refindEvery + 1)
	th.pollAll(ctx)
	if th.disc.runs != 2 {
		t.Errorf("discovery ran %d times after the limit", th.disc.runs)
	}
}

func TestConfigChangedRejectsInvalid(t *testing.T) {
	th := start(t, "de")
	if err := th.ConfigChanged(context.Background(), []byte(`{"poll_seconds":1}`)); err == nil {
		t.Error("invalid config accepted")
	}
	if err := th.ConfigChanged(context.Background(), []byte(`{"poll_seconds":60}`)); err != nil || th.cfg.PollSeconds != 60 {
		t.Errorf("valid config: %v %+v", err, th.cfg)
	}
}

func TestPollParallelDoesNotRace(t *testing.T) {
	th := start(t, "de")
	for i := 0; i < 20; i++ {
		ip := "192.168.2." + strconv.Itoa(i+1)
		b := newBulb("a8bb5100"+hex2(i)+"00", "ESP01_SHRGB_03")
		th.net.put(ip, b)
		th.mustAdd(t, ip, map[string]any{})
	}
	th.pollAll(context.Background())
	if len(th.out.devices) != 20 {
		t.Errorf("%d devices", len(th.out.devices))
	}
}
