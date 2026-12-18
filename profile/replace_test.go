package profile_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cyannuk/sing-box-win/core"
	"github.com/cyannuk/sing-box-win/importer"
	"github.com/cyannuk/sing-box-win/profile"
)

const vlessLink = "vless://11111111-2222-3333-4444-555555555555@new.example.com:8443?type=tcp&security=reality&pbk=Ihvbmd7DpGHNrc9nUc8QvXH6jWBkGYM8DWFaPsJ8bU0&sid=0123abcd&sni=www.apple.com&fp=chrome&flow=xtls-rprx-vision#New"

const awgConf = `[Interface]
PrivateKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
Address = 10.8.1.7/32

[Peer]
PublicKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = 203.0.113.30:30565
`

// A hand-written profile: comments, trailing commas, four-space indent,
// references to the replaced tag.
const handProfile = `{
    // my profile
    "log": {"level": "info"},
    "dns": {
        "servers": [
            {"type": "https", "tag": "remote", "server": "1.1.1.1", "detour": "vps"},
            {"type": "local", "tag": "local"},
        ],
        "final": "remote",
    },
    "outbounds": [
        {
            "type": "ssh", # old node
            "tag": "vps",
            "server": "old.example.com",
            "user": "root",
            "password": "secret",
            "detour": "hop",
            "connect_timeout": "5s",
            "domain_resolver": "local",
        },
        {"type": "ssh", "tag": "hop", "server": "127.0.0.1", "server_port": 22, "user": "u", "password": "p"},
        {"type": "direct", "tag": "direct"},
    ],
    "route": {
        "rules": [{"domain_suffix": ["example.org"], "outbound": "hop"}],
        "final": "vps", /* everything else */
    },
}
`

func link(t *testing.T, text string) importer.Node {
	t.Helper()
	result, err := importer.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return result.Nodes[0]
}

func TestNodes(t *testing.T) {
	nodes, err := profile.Nodes([]byte(handProfile), []byte(handProfile))
	if err != nil {
		t.Fatal(err)
	}
	want := []profile.Node{{Tag: "vps", Type: "ssh"}, {Tag: "hop", Type: "ssh"}}
	if len(nodes) != len(want) || nodes[0] != want[0] || nodes[1] != want[1] {
		t.Fatalf("nodes = %+v", nodes)
	}
}

func TestReplaceNode(t *testing.T) {
	out, err := profile.ReplaceNode([]byte(handProfile), "vps", link(t, vlessLink))
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	before, _, _ := strings.Cut(handProfile, "        {\n            \"type\": \"ssh\"")
	if !strings.HasPrefix(text, before) {
		t.Fatalf("text before the node changed:\n%s", text)
	}
	_, after, _ := strings.Cut(handProfile, "\"domain_resolver\": \"local\",\n        }")
	if !strings.HasSuffix(text, after) {
		t.Fatalf("text after the node changed:\n%s", text)
	}
	for _, s := range []string{
		"        {\n            \"type\": \"vless\",\n            \"tag\": \"vps\",\n            \"server\": \"new.example.com\",\n            \"server_port\": 8443,",
		`"detour": "hop"`, `"connect_timeout": "5s"`, `"domain_resolver": "local"`,
	} {
		if !strings.Contains(text, s) {
			t.Errorf("missing %s in:\n%s", s, text)
		}
	}
	for _, s := range []string{"old.example.com", "secret", `"root"`} {
		if strings.Contains(text, s) {
			t.Errorf("old field %s kept:\n%s", s, text)
		}
	}
	if err := core.Check(out); err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
}

func TestReplaceNodeMovesToEndpoints(t *testing.T) {
	out, err := profile.ReplaceNode([]byte(handProfile), "vps", link(t, awgConf))
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Check(out); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	nodes, err := profile.Nodes(out, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[1] != (profile.Node{Tag: "vps", Type: "wireguard", Endpoint: true}) {
		t.Fatalf("nodes = %+v\n%s", nodes, out)
	}
	if !strings.Contains(string(out), "\n    \"endpoints\": [\n        {\n            \"type\": \"wireguard\",\n            \"tag\": \"vps\",") {
		t.Fatalf("endpoints array:\n%s", out)
	}

	// And back: the endpoint becomes the last outbound.
	back, err := profile.ReplaceNode(out, "vps", link(t, vlessLink))
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Check(back); err != nil {
		t.Fatalf("%v\n%s", err, back)
	}
	if !strings.Contains(string(back), `"endpoints": []`) {
		t.Fatalf("endpoints not emptied:\n%s", back)
	}
}

func TestReplaceImportedProfile(t *testing.T) {
	for _, tun := range []bool{false, true} {
		content, err := importer.BuildProfile(link(t, awgConf), tun)
		if err != nil {
			t.Fatal(err)
		}
		out, err := profile.ReplaceNode(content, importer.ProxyTag, link(t, vlessLink))
		if err != nil {
			t.Fatal(err)
		}
		if err := core.Check(out); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		nodes, _ := profile.Nodes(out, out)
		if len(nodes) != 1 || nodes[0] != (profile.Node{Tag: importer.ProxyTag, Type: "vless"}) {
			t.Fatalf("nodes = %+v\n%s", nodes, out)
		}
	}
}

func TestReplaceNodeRefusals(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nodes.json"), []byte(`[{"type": "socks", "tag": "inc", "server": "127.0.0.1", "server_port": 1080}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := profile.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"outbounds": [{"$include": "nodes.json"}, {"type": "direct", "tag": "direct"}]}`)
	resolved, err := store.Resolve(raw)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := profile.Nodes(raw, resolved)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0] != (profile.Node{Tag: "inc", Type: "socks", Included: true}) {
		t.Fatalf("nodes = %+v", nodes)
	}
	node := link(t, vlessLink)
	for _, tag := range []string{"inc", "direct", "missing"} {
		if _, err := profile.ReplaceNode(raw, tag, node); err == nil {
			t.Errorf("%s: replaced", tag)
		}
	}
}

func TestReplaceNodeCRLFAndNumbers(t *testing.T) {
	content := strings.ReplaceAll(`{
  "outbounds": [
    {"type": "ssh", "tag": "vps", "server": "old.example.com", "user": "u", "password": "p", "routing_mark": 9007199254740993}
  ],
  "endpoints": []
}`, "\n", "\r\n")
	out, err := profile.ReplaceNode([]byte(content), "vps", link(t, vlessLink))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), "\n") != strings.Count(string(out), "\r\n") {
		t.Errorf("mixed line endings:\n%q", out)
	}
	if !strings.Contains(string(out), `"routing_mark": 9007199254740993`) {
		t.Errorf("routing_mark changed:\n%s", out)
	}
}
