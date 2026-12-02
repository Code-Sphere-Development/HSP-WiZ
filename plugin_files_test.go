package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The core validates the manifest itself (make check runs market pack).
// These tests check what market pack does not: the declared values, the
// configuration schema and the texts.

func readTexts(t *testing.T) map[string]map[string]string {
	t.Helper()
	texts := map[string]map[string]string{}
	for _, lang := range []string{"de", "en"} {
		b, err := os.ReadFile(filepath.Join("plugin", "i18n", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		tx := map[string]string{}
		if err := json.Unmarshal(b, &tx); err != nil {
			t.Fatal(err)
		}
		texts[lang] = tx
	}
	return texts
}

func readPage(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("plugin", "ui", "wiz-page.js"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestManifest(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("plugin", "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line, _, _ = strings.Cut(line, "#")
		k, v, ok := strings.Cut(line, ":")
		if ok && !strings.HasPrefix(k, " ") {
			got[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	want := map[string]string{"id": "wiz", "name": "{de: WiZ, en: WiZ}", "protocol": "1",
		"executable": "plugin-wiz", "config_schema": "schema.json", "translations": "i18n"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(got["version"]) {
		t.Errorf("version %q", got["version"])
	}
	for _, k := range []string{"builtin", "needs", "provides"} {
		if _, ok := got[k]; ok {
			t.Errorf("unexpected %s in the manifest", k)
		}
	}
	m := string(raw)
	for _, want := range []string{"id: wiz", "element: wiz-page", "id: add", "element: wiz-add-page", "script: ui/wiz-page.js",
		"add_device:", "page: add"} {
		if !strings.Contains(m, want) {
			t.Errorf("manifest lacks %q", want)
		}
	}
	if n := strings.Count(m, "min: admin"); n != 7 { // 2 pages + 5 actions
		t.Errorf("%d admin-only entries, want 7", n)
	}
	for _, bad := range []string{"min: control", "min: view"} {
		if strings.Contains(m, bad) {
			t.Errorf("manifest has %q", bad)
		}
	}
	for _, a := range []string{"list", "scan", "add", "add_all", "remove"} {
		if !strings.Contains(m, "{id: "+a+", min: admin}") {
			t.Errorf("action %s missing or not admin-only", a)
		}
	}
	// The handler knows exactly the declared actions.
	th := start(t, "de")
	for _, a := range []string{"list", "scan", "add", "add_all", "remove"} {
		if _, err := th.handler.Action(t.Context(), a, []byte("{}")); err != nil && errCode(err) == "unknown_action" {
			t.Errorf("declared action %s is unknown to the handler", a)
		}
	}
}

func TestSchema(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("plugin", "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Type       string   `json:"type"`
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Title   string `json:"title"`
			Default any    `json:"default"`
			Min     *int   `json:"minimum"`
			Max     *int   `json:"maximum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	if s.Type != "object" || len(s.Required) != 0 || len(s.Properties) != 1 {
		t.Errorf("schema = %+v", s)
	}
	p := s.Properties["poll_seconds"]
	if p.Type != "integer" || p.Min == nil || *p.Min != minPollSeconds || p.Max == nil || *p.Max != maxPollSeconds || p.Default != float64(defaultPollSeconds) {
		t.Errorf("poll_seconds = %+v", p)
	}
	for _, lang := range []string{"de", "en"} {
		tx := readTexts(t)[lang]
		for name, pr := range s.Properties {
			if pr.Title == "" || tx[pr.Title] == "" {
				t.Errorf("%s: no %s text for %q", name, lang, pr.Title)
			}
		}
	}
}

func TestTextsComplete(t *testing.T) {
	texts := readTexts(t)
	for k, v := range texts["de"] {
		if v == "" || texts["en"][k] == "" {
			t.Errorf("key %s: de %q, en %q", k, v, texts["en"][k])
		}
	}
	for k := range texts["en"] {
		if texts["de"][k] == "" {
			t.Errorf("key %s missing in de", k)
		}
	}
}

var pageKey = regexp.MustCompile(`'(wiz\.(?:ui|add|val)\.[a-z_.]+)'`)

// Every text key the page uses exists in both languages, and no stale keys
// remain.
func TestPageTextKeysBothWays(t *testing.T) {
	js := readPage(t)
	used := map[string]bool{}
	for _, m := range pageKey.FindAllStringSubmatch(js, -1) {
		used[m[1]] = true
	}
	if len(used) < 30 {
		t.Fatalf("found only %d keys", len(used))
	}
	for lang, tx := range readTexts(t) {
		for k := range used {
			if tx[k] == "" {
				t.Errorf("%s: no text for %s", lang, k)
			}
		}
		for k := range tx {
			dynamic := strings.HasPrefix(k, "wiz.err.") || strings.HasPrefix(k, "wiz.config.")
			if !used[k] && !dynamic {
				t.Errorf("%s: key %s is not used by the page", lang, k)
			}
		}
	}
}

// Every error code the plugin can return has a text.
func TestErrorCodesHaveTexts(t *testing.T) {
	var codes []string
	for _, f := range []string{"actions.go", "main.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`Errorf\("([a-z_]+)"`).FindAllStringSubmatch(string(b), -1) {
			codes = append(codes, m[1])
		}
	}
	codes = append(codes, "unavailable", "unreachable")
	skip := map[string]bool{"plugin_error": true, "send_failed": true, "invalid_result": true, "unsupported": true}
	for lang, tx := range readTexts(t) {
		for _, c := range codes {
			if !skip[c] && tx["wiz.err."+c] == "" {
				t.Errorf("%s: no text for error code %s", lang, c)
			}
		}
	}
}

// The page runs in a sandboxed iframe (allow-scripts only, opaque origin):
// no form submit, no window.top, no fetch except the guarded text fallback.
func TestPageWorksInSandbox(t *testing.T) {
	js := readPage(t)
	for _, bad := range []string{"createElement('form'", "el('form'", "addEventListener('submit'", "window.top", "window.parent", "parent.", "XMLHttpRequest", "localStorage", "document.cookie", "innerHTML"} {
		if strings.Contains(js, bad) {
			t.Errorf("page uses %q, which does not work in the sandbox", bad)
		}
	}
	if n := strings.Count(js, "fetch("); n != 1 || !strings.Contains(js, "window.origin === 'null'") {
		t.Errorf("%d fetch calls, the only one must be the text fallback guarded against the sandbox", n)
	}
	if !strings.Contains(js, "window.smarthome.t") || strings.Index(js, "window.smarthome.t") > strings.Index(js, "texts[key]") {
		t.Error("window.smarthome.t must be asked before the fallback texts")
	}
	if !strings.Contains(js, "type: 'button'") || !strings.Contains(js, "ev.key === 'Enter'") {
		t.Error("buttons must be type=button and Enter handled by hand")
	}
	if !strings.Contains(js, "window.smarthome.pluginAction(PLUGIN_ID") {
		t.Error("actions must go through window.smarthome.pluginAction")
	}
	for _, call := range regexp.MustCompile(`call\('(\w+)'`).FindAllStringSubmatch(js, -1) {
		switch call[1] {
		case "list", "scan", "add", "add_all", "remove":
		default:
			t.Errorf("page calls action %q", call[1])
		}
	}
}
