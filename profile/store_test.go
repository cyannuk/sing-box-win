package profile

import (
	"os"
	"reflect"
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
