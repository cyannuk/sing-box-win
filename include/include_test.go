package include

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func decode(t *testing.T, content []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(content, &value); err != nil {
		t.Fatalf("%v\n%s", err, content)
	}
	return value
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "parts/servers.json", `[
	  // servers
	  {"type": "vless", "tag": "a"},
	  {"$include": "parts/more.json"},
	]`)
	write(t, dir, "parts/more.json", `{"type": "ssh", "tag": "b"}`)
	write(t, dir, "parts/rules.json", `[{"domain_suffix": ["ru"], "outbound": "direct"}]`)
	write(t, dir, "parts/dns.json", `{"servers": [{"type": "local", "tag": "l"}]}`)

	profile := `{
	  "dns": {"$include": "parts/dns.json"},
	  "outbounds": [{"$include": "parts/servers.json"}, {"type": "direct", "tag": "direct"}],
	  "route": {"rules": [{"action": "sniff"}, {"$include": "parts/rules.json"}, {"ip_is_private": true, "outbound": "direct"}]}
	}`
	result, err := Resolve([]byte(profile), dir)
	if err != nil {
		t.Fatal(err)
	}
	want := decode(t, []byte(`{
	  "dns": {"servers": [{"type": "local", "tag": "l"}]},
	  "outbounds": [{"type": "vless", "tag": "a"}, {"type": "ssh", "tag": "b"}, {"type": "direct", "tag": "direct"}],
	  "route": {"rules": [{"action": "sniff"}, {"domain_suffix": ["ru"], "outbound": "direct"}, {"ip_is_private": true, "outbound": "direct"}]}
	}`))
	if got := decode(t, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %s", result)
	}
	if !strings.HasPrefix(string(result), `{"dns":`) {
		t.Errorf("key order lost: %s", result)
	}
}

func TestUnchangedWithoutPlaceholders(t *testing.T) {
	profile := []byte("{\n  // comment\n  \"log\": {\"level\": \"info\"},\n}")
	result, err := Resolve(profile, t.TempDir())
	if err != nil || string(result) != string(profile) {
		t.Fatalf("%q %v", result, err)
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.json", `[{"$include": "b.json"}]`)
	write(t, dir, "b.json", `[{"$include": "a.json"}]`)
	write(t, dir, "bad.json", `[{"type": }]`)
	write(t, dir, "two.json", "{\"tag\": \"a\"}\n{\"tag\": \"b\"}")
	for name, tc := range map[string]struct{ profile, want string }{
		"cycle":      {`{"outbounds": [{"$include": "a.json"}]}`, "include cycle"},
		"missing":    {`{"outbounds": [{"$include": "nope.json"}]}`, "nope.json"},
		"syntax":     {`{"outbounds": [{"$include": "bad.json"}]}`, "bad.json"},
		"extra key":  {`{"outbounds": [{"$include": "a.json", "tag": "x"}]}`, "only key"},
		"not str":    {`{"outbounds": [{"$include": 1}]}`, "non-empty file path"},
		"root":       {`{"$include": "a.json"}`, "whole profile"},
		"two values": {`{"outbounds": [{"$include": "two.json"}]}`, "two.json"},
		"trailing":   {`{"outbounds": [{"$include": "a.json"}]} x`, "invalid character"},
	} {
		_, err := Resolve([]byte(tc.profile), dir)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
	_, err := Resolve([]byte(`{"outbounds": [{"$include": "bad.json"}]}`), dir)
	if err == nil || !strings.HasPrefix(err.Error(), "outbounds: [0]: bad.json:") {
		t.Errorf("error path: %v", err)
	}
}

func TestIncludeTags(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "rule_set.json", `[
	  {"tag": "tw", "type": "remote", "format": "binary", "url": "https://example.com/tw.srs"},
	  {"$include": "more.json"},
	]`)
	write(t, dir, "more.json", `{"tag": "fb", "type": "remote", "format": "binary", "url": "https://example.com/fb.srs"}`)
	write(t, dir, "single.json", `{"tag": "one", "type": "inline", "rules": []}`)
	write(t, dir, "notag.json", `[{"type": "inline"}]`)
	write(t, dir, "scalar.json", `"x"`)

	profile := `{
	  "route": {
	    "rule_set": [{"$include": "rule_set.json"}],
	    "rules": [
	      {"rule_set": ["custom", {"$include_tags": "rule_set.json"}], "outbound": "proxy"},
	      {"rule_set": {"$include_tags": "single.json"}, "outbound": "direct"}
	    ]
	  }
	}`
	result, err := Resolve([]byte(profile), dir)
	if err != nil {
		t.Fatal(err)
	}
	got := decode(t, result).(map[string]any)["route"].(map[string]any)
	sets := got["rule_set"].([]any)
	if len(sets) != 2 || sets[1].(map[string]any)["tag"] != "fb" {
		t.Errorf("rule_set: %v", sets)
	}
	rules := got["rules"].([]any)
	if tags := rules[0].(map[string]any)["rule_set"]; !reflect.DeepEqual(tags, []any{"custom", "tw", "fb"}) {
		t.Errorf("tags spliced into array: %v", tags)
	}
	if tags := rules[1].(map[string]any)["rule_set"]; !reflect.DeepEqual(tags, []any{"one"}) {
		t.Errorf("tags as value: %v", tags)
	}

	for file, want := range map[string]string{
		"notag.json":  `no "tag"`,
		"scalar.json": "expects an array",
		"none.json":   "none.json",
	} {
		_, err := Resolve([]byte(`{"rules": [{"rule_set": [{"$include_tags": "`+file+`"}]}]}`), dir)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", file, err, want)
		}
	}
	if _, err := Resolve([]byte(`{"$include_tags": "rule_set.json"}`), dir); err == nil {
		t.Error("whole-profile $include_tags must fail")
	}
	if _, err := Resolve([]byte(`{"x": [{"$include_tags": "rule_set.json", "tag": "y"}]}`), dir); err == nil {
		t.Error("extra key must fail")
	}
}

func TestNumbersExact(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "out.json", `{"type": "direct", "tag": "d", "routing_mark": 9007199254740993}`)
	result, err := Resolve([]byte(`{"x": 12345678901234567890, "f": 1.5, "outbounds": [{"$include": "out.json"}], /* c */}  // end`), dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"9007199254740993", "12345678901234567890", "1.5"} {
		if !strings.Contains(string(result), want) {
			t.Errorf("%s lost: %s", want, result)
		}
	}
}
