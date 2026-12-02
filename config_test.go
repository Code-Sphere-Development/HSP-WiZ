package main

import (
	"encoding/json"
	"testing"
)

func TestParseConfig(t *testing.T) {
	for _, raw := range []string{"", "null", "{}"} {
		if c, err := parseConfig(json.RawMessage(raw)); err != nil || c.PollSeconds != defaultPollSeconds {
			t.Errorf("parseConfig(%q) = %+v, %v", raw, c, err)
		}
	}
	if c, err := parseConfig(json.RawMessage(`{"poll_seconds":30}`)); err != nil || c.PollSeconds != 30 || c.interval().Seconds() != 30 {
		t.Errorf("30: %+v, %v", c, err)
	}
	for _, raw := range []string{`{"poll_seconds":4}`, `{"poll_seconds":301}`, `{"poll_seconds":"x"}`, `[`} {
		if _, err := parseConfig(json.RawMessage(raw)); err == nil {
			t.Errorf("parseConfig(%q) accepted", raw)
		}
	}
}
