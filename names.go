package main

import "strings"

// defaultLocale is used when the core sends no or an unknown language.
const defaultLocale = "de"

// normalizeLocale reduces the system language sent by the core ("de", "en",
// perhaps "de-DE") to a supported one; anything else becomes "de".
func normalizeLocale(locale string) string {
	l := strings.ToLower(strings.TrimSpace(locale))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	if l == "de" || l == "en" {
		return l
	}
	return defaultLocale
}

var textDE = map[string]string{
	"light":         "Licht",
	"switch":        "Schalter",
	"scene":         "Szene",
	"power":         "Leistung",
	"rssi":          "WLAN-Signal",
	"default_light": "WiZ Lampe",
	"default_plug":  "WiZ Steckdose",
}

var textEN = map[string]string{
	"light":         "Light",
	"switch":        "Switch",
	"scene":         "Scene",
	"power":         "Power",
	"rssi":          "Wi-Fi signal",
	"default_light": "WiZ light",
	"default_plug":  "WiZ plug",
}

// text returns the name with the given key in the locale (normalized here).
func text(locale, key string) string {
	if normalizeLocale(locale) == "en" {
		return textEN[key]
	}
	return textDE[key]
}
