package core_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cyannuk/sing-box-win/core"
	"github.com/cyannuk/sing-box-win/include"
)

func TestIncludeTagsProfile(t *testing.T) {
	dir := t.TempDir()
	ruleSets := `[
  {"tag": "tw", "type": "remote", "format": "binary",
   "url": "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/tw.srs", "update_interval": "8h0m0s"},
  {"tag": "fb", "type": "remote", "format": "binary",
   "url": "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/fb.srs", "update_interval": "8h0m0s"}
]`
	if err := os.WriteFile(filepath.Join(dir, "rule_set.json"), []byte(ruleSets), 0o644); err != nil {
		t.Fatal(err)
	}
	profile := `{
  "outbounds": [{"type": "direct", "tag": "direct"}, {"type": "block", "tag": "block"}],
  "route": {
    "rule_set": [{"$include": "rule_set.json"}],
    "rules": [{"rule_set": [{"$include_tags": "rule_set.json"}], "outbound": "block"}],
    "final": "direct"
  }
}`
	resolved, err := include.Resolve([]byte(profile), dir)
	if err != nil {
		t.Fatal(err)
	}
	options, err := core.Parse(resolved)
	if err != nil {
		t.Fatal(err)
	}
	if got := options.Route.Rules[0].DefaultOptions.RuleSet; len(got) != 2 || got[0] != "tw" || got[1] != "fb" {
		t.Fatalf("rule_set tags: %v", got)
	}
	if err := core.Check(resolved); err != nil {
		t.Fatal(err)
	}
}
