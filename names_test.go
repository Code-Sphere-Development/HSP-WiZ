package main

import (
	"strings"
	"testing"
)

func TestNormalizeLocale(t *testing.T) {
	for in, want := range map[string]string{"de": "de", "en": "en", "en-US": "en", "DE_de": "de", "": "de", "fr": "de"} {
		if got := normalizeLocale(in); got != want {
			t.Errorf("normalizeLocale(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNamesCompleteInBothLanguages(t *testing.T) {
	if len(textDE) != len(textEN) {
		t.Fatalf("de has %d, en %d names", len(textDE), len(textEN))
	}
	for k, v := range textDE {
		if v == "" || textEN[k] == "" {
			t.Errorf("key %s: de %q en %q", k, v, textEN[k])
		}
	}
	if text("en", "light") != "Light" || text("de", "light") != "Licht" || text("fr", "scene") != "Szene" {
		t.Error("text() does not follow the locale")
	}
}

func TestSceneTable(t *testing.T) {
	seen := map[int]bool{}
	for _, s := range scenes {
		if seen[s.ID] || s.De == "" || s.En == "" {
			t.Errorf("scene %+v duplicated or unnamed", s)
		}
		seen[s.ID] = true
	}
	de, en := sceneLabels("de"), sceneLabels("en")
	if de["1"] != "Ozean" || en["1"] != "Ocean" || de["0"] != "Keine" || en["1000"] != "Rhythm" {
		t.Errorf("labels de %v en %v", de["1"], en["1"])
	}
	f := features{color: true, tunable: true}
	opts := sceneOptions(f)
	if len(opts) != 36 || opts[0] != "1" || strings.Contains(strings.Join(opts, ","), "1000") {
		t.Errorf("RGB options = %v", opts)
	}
	for _, f := range []features{{color: true, tunable: true}, {tunable: true}, {}} {
		for _, o := range sceneOptions(f) {
			if de[o] == "" || en[o] == "" {
				t.Errorf("option %s has no label", o)
			}
		}
	}
	if validScene(1, features{}) || !validScene(14, features{}) || validScene(0, features{color: true}) {
		t.Error("validScene")
	}
}
