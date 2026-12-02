package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := store{dir}
	in := []deviceSpec{
		{MAC: "a8:bb:50:00:00:01", IP: "192.168.1.20", Name: "Sofa", Module: "ESP01_SHRGB_03", KelvinMin: 2200, KelvinMax: 6500, Color: true, Tunable: true},
		{MAC: "a8:bb:50:00:00:02", IP: "192.168.1.21", Name: "Stecker", Module: "ESP10_SOCKET_06", Plug: true, Power: true},
	}
	if err := s.save(in); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, storeFile))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("stat = %v, %v", st, err)
	}
	out, skipped, err := s.load()
	if err != nil || len(skipped) != 0 || len(out) != 2 || out[0] != in[0] || out[1] != in[1] {
		t.Errorf("load = %+v, %v, %v", out, skipped, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestStoreMissingAndNoDir(t *testing.T) {
	if specs, sk, err := (store{t.TempDir()}).load(); err != nil || specs != nil || sk != nil {
		t.Errorf("missing file: %v %v %v", specs, sk, err)
	}
	if _, _, err := (store{}).load(); err != nil {
		t.Error(err)
	}
	if err := (store{}).save(nil); err == nil {
		t.Error("save without a directory must fail")
	}
}

func TestStoreSkipsBadRecords(t *testing.T) {
	dir := t.TempDir()
	raw := `{"devices":[
	 {"mac":"a8bb50000001","ip":"192.168.1.20","name":"ok"},
	 {"mac":"nope","ip":"192.168.1.21","name":"bad mac"},
	 {"mac":"a8bb50000003","ip":"8.8.8.8","name":"public ip"},
	 {"mac":"A8:BB:50:00:00:01","ip":"192.168.1.22","name":"repeated"}]}`
	if err := os.WriteFile(filepath.Join(dir, storeFile), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	specs, skipped, err := store{dir}.load()
	if err != nil || len(specs) != 1 || specs[0].MAC != "a8:bb:50:00:00:01" || len(skipped) != 3 {
		t.Errorf("specs %+v skipped %v err %v", specs, skipped, err)
	}
	if err := os.WriteFile(filepath.Join(dir, storeFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (store{dir}).load(); err == nil {
		t.Error("invalid JSON must be an error")
	}
}
