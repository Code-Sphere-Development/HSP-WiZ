package main

import (
	"context"
	"net/netip"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func mustAddr(s string) (a netip.Addr) {
	a, err := parseIP(s)
	if err != nil {
		panic(err)
	}
	return a
}

func cmdSetup(t *testing.T) (*testHandler, *fakeBulb) {
	t.Helper()
	th := start(t, "de")
	b := th.net.put("192.168.1.20", rgbBulb())
	th.mustAdd(t, "192.168.1.20", map[string]any{})
	b.sets = nil
	return th, b
}

func TestLightCommands(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want map[string]any
	}{
		{"turn_on", nil, map[string]any{"state": true}},
		{"turn_off", nil, map[string]any{"state": false}},
		{"set_brightness", map[string]any{"value": 55.0}, map[string]any{"state": true, "dimming": 55}},
		{"set_brightness", map[string]any{"value": 3.0}, map[string]any{"state": true, "dimming": 10}}, // lowest level
		{"set_brightness", map[string]any{"value": 0.0}, map[string]any{"state": false}},
		{"set_brightness", map[string]any{"value": 100.0}, map[string]any{"state": true, "dimming": 100}},
		{"set_color_temp", map[string]any{"kelvin": 4000.0}, map[string]any{"state": true, "temp": 4000}},
		{"set_color_temp", map[string]any{"kelvin": 1500.0}, map[string]any{"state": true, "temp": 2200}}, // clamped to the bulb
		{"set_color_temp", map[string]any{"kelvin": 9000.0}, map[string]any{"state": true, "temp": 6500}},
		{"set_color", map[string]any{"rgb": "#ff8000"}, map[string]any{"state": true, "r": 255, "g": 128, "b": 0}},
	}
	for _, c := range cases {
		th, b := cmdSetup(t)
		if err := th.Command(context.Background(), "wiz-a8bb50000001/light", c.name, c.args); err != nil {
			t.Errorf("%s %v: %v", c.name, c.args, err)
			continue
		}
		if len(b.sets) != 1 || len(b.sets[0]) != len(c.want) {
			t.Errorf("%s %v: sent %v, want %v", c.name, c.args, b.sets, c.want)
			continue
		}
		for k, v := range c.want {
			if b.sets[0][k] != v {
				t.Errorf("%s %v: %s = %v, want %v", c.name, c.args, k, b.sets[0][k], v)
			}
		}
	}
}

func TestCommandReportsNewStateRightAway(t *testing.T) {
	th, _ := cmdSetup(t)
	ctx := context.Background()
	if err := th.Command(ctx, "wiz-a8bb50000001/light", "set_color", map[string]any{"rgb": "#0000ff"}); err != nil {
		t.Fatal(err)
	}
	st := th.out.state("wiz-a8bb50000001/light")
	if st.rep["color"] != "#0000ff" || st.rep["on"] != true {
		t.Errorf("state = %+v", st)
	}
	if err := th.Command(ctx, "wiz-a8bb50000001/light", "set_color_temp", map[string]any{"kelvin": 3000.0}); err != nil {
		t.Fatal(err)
	}
	st = th.out.state("wiz-a8bb50000001/light")
	if st.rep["color_temp"] != float64(3000) {
		t.Errorf("state = %+v", st)
	}
	if _, has := st.rep["color"]; has {
		t.Errorf("color still reported in white mode: %+v", st)
	}
	if err := th.Command(ctx, "wiz-a8bb50000001/scene", "select_option", map[string]any{"option": "4"}); err != nil {
		t.Fatal(err)
	}
	if s := th.out.state("wiz-a8bb50000001/scene"); s.rep["option"] != "4" {
		t.Errorf("scene = %+v", s)
	}
}

func TestToggle(t *testing.T) {
	th, b := cmdSetup(t)
	ctx := context.Background()
	for i, want := range []bool{false, true} {
		if err := th.Command(ctx, "wiz-a8bb50000001/light", "toggle", nil); err != nil {
			t.Fatal(err)
		}
		if b.sets[i]["state"] != want {
			t.Errorf("toggle %d sent %v, want %v", i, b.sets[i], want)
		}
	}
}

func TestSceneCommand(t *testing.T) {
	th, b := cmdSetup(t)
	ctx := context.Background()
	if err := th.Command(ctx, "wiz-a8bb50000001/scene", "select_option", map[string]any{"option": "12"}); err != nil {
		t.Fatal(err)
	}
	if b.sets[0]["sceneId"] != 12 || b.sets[0]["state"] != true {
		t.Errorf("sent %v", b.sets)
	}
	for _, opt := range []any{"0", "37", "1000", "abc", "", "1x", 5.0, nil} {
		err := th.Command(ctx, "wiz-a8bb50000001/scene", "select_option", map[string]any{"option": opt})
		if errCode(err) != "invalid_args" {
			t.Errorf("option %v: %v", opt, err)
		}
	}
	if len(b.sets) != 1 {
		t.Errorf("invalid scenes were sent: %v", b.sets)
	}
}

func TestPlugCommands(t *testing.T) {
	th := start(t, "de")
	b := th.net.put("192.168.1.21", plugBulb(2000))
	th.mustAdd(t, "192.168.1.21", map[string]any{})
	ctx := context.Background()
	if err := th.Command(ctx, "wiz-a8bb50000002/switch", "turn_on", nil); err != nil {
		t.Fatal(err)
	}
	if b.sets[0]["state"] != true || th.out.state("wiz-a8bb50000002/switch").rep["on"] != true {
		t.Errorf("sent %v", b.sets)
	}
	if err := th.Command(ctx, "wiz-a8bb50000002/switch", "set_brightness", map[string]any{"value": 5.0}); errCode(err) != "invalid_args" {
		t.Errorf("brightness on a plug: %v", err)
	}
	if err := th.Command(ctx, "wiz-a8bb50000002/light", "turn_on", nil); errCode(err) != "invalid_args" {
		t.Errorf("light on a plug: %v", err)
	}
	if err := th.Command(ctx, "wiz-a8bb50000002/scene", "select_option", map[string]any{"option": "9"}); errCode(err) != "invalid_args" {
		t.Errorf("scene on a plug: %v", err)
	}
}

func TestInvalidCommands(t *testing.T) {
	th, b := cmdSetup(t)
	ctx := context.Background()
	tw := th.net.put("192.168.1.30", newBulb("a8bb50000003", "ESP56_SHTW3_01"))
	th.mustAdd(t, "192.168.1.30", map[string]any{})
	tw.sets = nil
	cases := []struct {
		cap, name string
		args      map[string]any
	}{
		{"wiz-a8bb50000001/light", "explode", nil},
		{"wiz-a8bb50000001/light", "set_brightness", map[string]any{"value": 101.0}},
		{"wiz-a8bb50000001/light", "set_brightness", map[string]any{"value": -1.0}},
		{"wiz-a8bb50000001/light", "set_brightness", map[string]any{"value": "5"}},
		{"wiz-a8bb50000001/light", "set_brightness", nil},
		{"wiz-a8bb50000001/light", "set_color", map[string]any{"rgb": "ff8000"}},
		{"wiz-a8bb50000001/light", "set_color", map[string]any{"rgb": "#000000"}},
		{"wiz-a8bb50000001/light", "set_color", map[string]any{"rgb": "#gg0000"}},
		{"wiz-a8bb50000001/light", "set_color", map[string]any{}},
		{"wiz-a8bb50000001/light", "set_color_temp", map[string]any{}},
		{"wiz-a8bb50000001/rssi", "turn_on", nil},
		{"wiz-a8bb50000001/nothing", "turn_on", nil},
		{"wiz-unknown/light", "turn_on", nil},
		{"garbage", "turn_on", nil},
		{"wiz-a8bb50000003/light", "set_color", map[string]any{"rgb": "#ff0000"}}, // white-only bulb
		{"wiz-a8bb50000001/scene", "turn_on", nil},
	}
	for _, c := range cases {
		if err := th.Command(ctx, c.cap, c.name, c.args); errCode(err) != "invalid_args" {
			t.Errorf("%s %s %v: %v", c.cap, c.name, c.args, err)
		}
	}
	if len(b.sets) != 0 || len(tw.sets) != 0 {
		t.Errorf("invalid commands reached the device: %v %v", b.sets, tw.sets)
	}
}

func TestCommandErrors(t *testing.T) {
	th, b := cmdSetup(t)
	ctx := context.Background()
	b.down = true
	if err := th.Command(ctx, "wiz-a8bb50000001/light", "turn_on", nil); err != pluginsdk.ErrUnavailable {
		t.Errorf("silent device: %v", err)
	}
	if err := th.Command(ctx, "wiz-a8bb50000001/light", "toggle", nil); err != pluginsdk.ErrUnavailable {
		t.Errorf("toggle on a silent device: %v", err)
	}
	if err := commandError(&deviceError{Code: -1, Message: "nope"}); errCode(err) != "device_error" {
		t.Errorf("device error: %v", err)
	}
	if err := commandError(context.Canceled); err != context.Canceled {
		t.Errorf("cancel: %v", err)
	}
}

func TestSnapshotUnsupported(t *testing.T) {
	th := start(t, "de")
	if _, _, err := th.Snapshot(context.Background(), "x"); errCode(err) != "unsupported" {
		t.Errorf("err = %v", err)
	}
}
