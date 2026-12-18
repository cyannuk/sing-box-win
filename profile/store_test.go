package profile

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestStore(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Create(`a/b:c`, []byte("{}"))
	if err != nil || first != "a_b_c" {
		t.Fatalf("%q %v", first, err)
	}
	second, _ := store.Create(`a/b:c`, []byte("{}"))
	if second != "a_b_c (2)" {
		t.Fatalf("%q", second)
	}
	names, _ := store.List()
	if !reflect.DeepEqual(names, []string{"a_b_c", "a_b_c (2)"}) {
		t.Fatalf("%v", names)
	}
	if _, err := store.Load("../x"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if settings := store.LoadSettings(); !settings.ImportWithTun {
		t.Fatal("ImportWithTun must default to true")
	}
	if err := store.SaveSettings(Settings{LastProfile: "a_b_c"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Dir+"/settings.json", []byte(`{"last_profile":"a_b_c","import_with_tun":false,"check_outbound":"vps"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if settings := store.LoadSettings(); len(settings.CheckOutbound) != 1 || settings.CheckOutbound[0] != "vps" {
		t.Fatalf("check_outbound as a string: %+v", settings)
	}
	if err := os.WriteFile(store.Dir+"/settings.json", []byte(`{"last_profile":"a_b_c","import_with_tun":false,"check_outbound":["a","b"],"check_inbound":"mixed-in","speed_test_config_url":"https://nq.example/config"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if settings := store.LoadSettings(); len(settings.CheckOutbound) != 2 || settings.CheckOutbound[1] != "b" ||
		len(settings.CheckInbound) != 1 || settings.CheckInbound[0] != "mixed-in" ||
		settings.SpeedTestConfigURL != "https://nq.example/config" {
		t.Fatalf("check_outbound as an array: %+v", settings)
	}
	// Edited by hand: comments and trailing commas as in profiles.
	if err := os.WriteFile(store.Dir+"/settings.json", []byte("{\n  // proxies\n  \"check_outbound\": [\"a\",],\n  \"speed_test_config_url\": \"https://nq.example/c\",\n}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if settings, err := store.ReadSettings(); err != nil || len(settings.CheckOutbound) != 1 || settings.SpeedTestConfigURL != "https://nq.example/c" || !settings.ImportWithTun {
		t.Fatalf("commented settings: %+v %v", settings, err)
	}
	if err := os.WriteFile(store.Dir+"/settings.json", []byte(`{"check_outbound": ["a"] "x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if settings, err := store.ReadSettings(); err == nil || len(settings.CheckOutbound) != 0 || !settings.ImportWithTun {
		t.Fatalf("invalid settings must fail with the defaults: %+v %v", settings, err)
	}
	if err := os.WriteFile(store.Dir+"/settings.json", []byte(`{"last_profile":"a_b_c","import_with_tun":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if settings := store.LoadSettings(); settings.LastProfile != "a_b_c" || settings.ImportWithTun {
		t.Fatalf("%+v", settings)
	}
	if _, err := os.Stat(store.ProfilesDir()); err != nil {
		t.Fatal(err)
	}
}

func TestLoadResolved(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(store.Dir+"/parts", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Dir+"/parts/out.json", []byte(`[{"type":"direct","tag":"d"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	name, _ := store.Create("p", []byte(`{"outbounds":[{"$include":"parts/out.json"}]}`))
	content, err := store.LoadResolved(name)
	if err != nil || string(content) != `{"outbounds":[{"type":"direct","tag":"d"}]}` {
		t.Fatalf("%s %v", content, err)
	}
	if names, _ := store.List(); len(names) != 1 {
		t.Fatalf("fragments must not be listed as profiles: %v", names)
	}
}

func TestSave(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save("missing", []byte("{}")); err == nil {
		t.Fatal("saved a profile that does not exist")
	}
	name, err := store.Create("p", []byte(`{"old":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(name, []byte(`{"new":1}`)); err != nil {
		t.Fatal(err)
	}
	if content, _ := store.Load(name); string(content) != `{"new":1}` {
		t.Fatalf("content = %s", content)
	}
	if backup, _ := os.ReadFile(store.path(name) + ".bak"); string(backup) != `{"old":1}` {
		t.Fatalf("backup = %s", backup)
	}
	if names, _ := store.List(); !reflect.DeepEqual(names, []string{name}) {
		t.Fatalf("names = %v", names)
	}
}

func TestNames(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a", 70)
	spaced := strings.Repeat("b", 63) + " c" // truncation ends with a space
	for _, tc := range []struct{ name, first, second string }{
		{long, strings.Repeat("a", 64), strings.Repeat("a", 60) + " (2)"},
		{spaced, strings.Repeat("b", 63), strings.Repeat("b", 60) + " (2)"},
		{"con", "_con", "_con (2)"},
		{"NUL.txt", "_NUL.txt", "_NUL.txt (2)"},
		{"x.", "x", "x (2)"},
	} {
		first, err := store.Create(tc.name, []byte("{}"))
		if err != nil || first != tc.first {
			t.Fatalf("%q: %q %v, want %q", tc.name, first, err, tc.first)
		}
		second, err := store.Create(tc.name, []byte("{}"))
		if err != nil || second != tc.second {
			t.Fatalf("%q again: %q %v, want %q", tc.name, second, err, tc.second)
		}
		for _, name := range []string{first, second} {
			if _, err := store.Load(name); err != nil {
				t.Fatalf("load %q: %v", name, err)
			}
			if err := store.Save(name, []byte("{}")); err != nil {
				t.Fatalf("save %q: %v", name, err)
			}
		}
	}
	// A profile placed by hand with a longer name is listed and loads.
	hand := strings.Repeat("h", 80)
	if err := os.WriteFile(filepath.Join(store.ProfilesDir(), hand+".json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	names, _ := store.List()
	if !slices.Contains(names, hand) {
		t.Fatalf("hand-made profile not listed: %v", names)
	}
	if _, err := store.Load(hand); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "../x", `a\b`, "x.", "x ", " x", "CON", "com1.cfg"} {
		if _, err := store.Load(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
