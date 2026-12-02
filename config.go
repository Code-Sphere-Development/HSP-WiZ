package main

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	minPollSeconds     = 5
	maxPollSeconds     = 300
	defaultPollSeconds = 15
)

// config is the plugin configuration.
type config struct {
	PollSeconds int `json:"poll_seconds"`
}

func (c config) interval() time.Duration { return time.Duration(c.PollSeconds) * time.Second }

// parseConfig reads the configuration; empty input gives the defaults.
func parseConfig(raw json.RawMessage) (config, error) {
	c := config{PollSeconds: defaultPollSeconds}
	if len(raw) == 0 || string(raw) == "null" {
		return c, nil
	}
	var in struct {
		PollSeconds *int `json:"poll_seconds"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return c, fmt.Errorf("configuration is not valid: %w", err)
	}
	if in.PollSeconds != nil {
		if *in.PollSeconds < minPollSeconds || *in.PollSeconds > maxPollSeconds {
			return c, fmt.Errorf("poll_seconds must be between %d and %d", minPollSeconds, maxPollSeconds)
		}
		c.PollSeconds = *in.PollSeconds
	}
	return c, nil
}
