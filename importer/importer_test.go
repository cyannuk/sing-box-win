package importer_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cyannuk/sing-box-win/core"
	"github.com/cyannuk/sing-box-win/importer"
)

const awgConf = `[Interface]
PrivateKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
Address = 10.8.1.7/32
DNS = 1.1.1.1, 8.8.8.8
Jc = 4
Jmin = 10
Jmax = 50
S1 = 55
S2 = 42
S3 = 40
S4 = 12
H1 = 43613244-384550127
H2 = 2
H3 = 3
H4 = 4
I1 = <b 0x5c000000>
HeaderProtectionKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
ContentPaddingAddition = 10-100
RekeyAfterTime = 100-120
RandomTrailers = on
DisableCookies = off

[Peer]
PublicKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
PresharedKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = 203.0.113.30:30565
PersistentKeepalive = 25-35
`

const plainWG = `[Interface]
PrivateKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
Address = 10.0.0.2
MTU = 1420

[Peer]
PublicKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
Endpoint = [2001:db8::1]:51820
PersistentKeepalive = 25
`

var links = []string{
	"vless://11111111-2222-3333-4444-555555555555@example.com:443?type=tcp&security=reality&pbk=Ihvbmd7DpGHNrc9nUc8QvXH6jWBkGYM8DWFaPsJ8bU0&sid=0123abcd&sni=www.apple.com&fp=chrome&flow=xtls-rprx-vision#Reality%20node",
	"vless://11111111-2222-3333-4444-555555555555@example.com:443?type=xhttp&security=tls&sni=example.com&path=%2Fxh&mode=stream-one&alpn=h2,http/1.1&extra=%7B%22xPaddingBytes%22%3A%22100-1000%22%2C%22noGRPCHeader%22%3Atrue%2C%22scMaxEachPostBytes%22%3A1000000%2C%22xmux%22%3A%7B%22maxConcurrency%22%3A%2216-32%22%2C%22hKeepAlivePeriod%22%3A30%7D%2C%22downloadSettings%22%3A%7B%7D%7D#xhttp",
	"vless://11111111-2222-3333-4444-555555555555@example.com:443?type=ws&security=tls&path=%2Fws%3Fed%3D2048&host=cdn.example.com#ws",
	"vless://11111111-2222-3333-4444-555555555555@example.com:443?type=grpc&security=tls&serviceName=svc&fp=firefox",
	"vless://11111111-2222-3333-4444-555555555555@example.com:80?type=httpupgrade&path=%2Fup&host=h.example.com",
	"ssh://root:secret@198.51.100.4:2222?host_key=ssh-ed25519%20AAAAC3NzaC1lZDI1NTE5AAAAILzXO8p%2BKiwc%2F1uz6Etz%2FsFAmaGtWEzUMw%2BUqqlKJtbj#ssh%20box",
}

func checkProfile(t *testing.T, node importer.Node, tun bool) {
	t.Helper()
	content, err := importer.BuildProfile(node, tun)
	if err != nil {
		t.Fatal(err)
	}
	options, err := core.Parse(content)
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, content)
	}
	if core.NeedsElevation(options) != tun {
		t.Fatalf("NeedsElevation = %v, want %v", !tun, tun)
	}
	if !tun { // creating a TUN inbound needs privileges on the test host
		if err := core.Check(content); err != nil {
			t.Fatalf("check: %v\n%s", err, content)
		}
	}
}

func TestLinks(t *testing.T) {
	result, err := importer.Parse(strings.Join(links, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Nodes) != len(links) || len(result.Skipped) != 0 {
		t.Fatalf("nodes %d, skipped %v", len(result.Nodes), result.Skipped)
	}
	for _, node := range result.Nodes {
		checkProfile(t, node, false)
		checkProfile(t, node, true)
	}
	if result.Nodes[0].Name != "Reality node" {
		t.Errorf("name = %q", result.Nodes[0].Name)
	}
	xhttp := result.Nodes[1].Options["transport"].(map[string]any)
	if xhttp["no_grpc_header"] != true || xhttp["sc_max_each_post_bytes"] != "1000000" || xhttp["mode"] != "stream-one" {
		t.Errorf("xhttp extra not mapped: %v", xhttp)
	}
	if _, ok := xhttp["download_settings"]; ok {
		t.Errorf("unsupported key kept: %v", xhttp)
	}
	ws := result.Nodes[2].Options["transport"].(map[string]any)
	if ws["path"] != "/ws" || ws["max_early_data"] != 2048 {
		t.Errorf("ws early data not mapped: %v", ws)
	}
}

func TestWireGuard(t *testing.T) {
	for _, conf := range []string{awgConf, plainWG} {
		result, err := importer.Parse(conf)
		if err != nil {
			t.Fatal(err)
		}
		node := result.Nodes[0]
		if !node.Endpoint {
			t.Fatal("expected an endpoint")
		}
		checkProfile(t, node, false)
		checkProfile(t, node, true)
	}
	result, _ := importer.Parse(awgConf)
	node := result.Nodes[0]
	if node.DNS != "1.1.1.1" || node.Options["h1"] != "43613244-384550127" || node.Options["random_trailers"] != true || node.Options["mtu"] != importer.DefaultMTU {
		data, _ := json.Marshal(node.Options)
		t.Errorf("unexpected mapping: dns=%q %s", node.DNS, data)
	}
}

func TestRejects(t *testing.T) {
	for _, text := range []string{
		"vmess://abc",
		"vless://uuid@host?type=tcp", // no port
		"vless://11111111-2222-3333-4444-555555555555@h:1?security=reality", // no pbk
		"[Interface]\nAddress = 10.0.0.2\n[Peer]\nPublicKey = x\nEndpoint = 1.2.3.4:5",
	} {
		if _, err := importer.Parse(text); err == nil {
			t.Errorf("expected error for %q", text)
		}
	}
}

func TestFullProfile(t *testing.T) {
	result, err := importer.Parse(`{"outbounds":[{"type":"direct","tag":"d"}]}`)
	if err != nil || result.Profile == nil {
		t.Fatal(err)
	}
	if _, err := core.Parse([]byte(`{"outbounds":[{"type":"vmess","tag":"x"}]}`)); err == nil {
		t.Error("vmess must be rejected by the restricted registry")
	}
}

func TestCamelToSnake(t *testing.T) {
	// exercised through the extra mapping; keep a direct sanity check
	result, err := importer.Parse("vless://11111111-2222-3333-4444-555555555555@e.com:443?type=xhttp&extra=%7B%22uplinkHTTPMethod%22%3A%22PUT%22%7D")
	if err != nil {
		t.Fatal(err)
	}
	transport := result.Nodes[0].Options["transport"].(map[string]any)
	if transport["uplink_http_method"] != "PUT" {
		t.Errorf("got %v", transport)
	}
}

func TestWireGuardWgQuickSyntax(t *testing.T) {
	conf := `[interface]
PrivateKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU= # key
Address = 10.0.0.2/32  # IPv4
Address = fd00::2/128
DNS = 10.0.0.1
DNS = 1.1.1.1
J1 = <b 0x01>
J2 = <b 0x02>
J3 = <b 0x03>
Itime = 60

[Peer]
PublicKey = cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=
AllowedIPs = 0.0.0.0/0
AllowedIPs = ::/0
Endpoint = 203.0.113.30:51820
PersistentKeepalive = off
`
	result, err := importer.Parse(conf)
	if err != nil {
		t.Fatal(err)
	}
	node := result.Nodes[0]
	peer := node.Options["peers"].([]map[string]any)[0]
	address, _ := json.Marshal(node.Options["address"])
	allowed, _ := json.Marshal(peer["allowed_ips"])
	if string(address) != `["10.0.0.2/32","fd00::2/128"]` || string(allowed) != `["0.0.0.0/0","::/0"]` ||
		node.DNS != "10.0.0.1" || node.Options["private_key"] != "cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=" {
		t.Fatalf("address %s, allowed_ips %s, dns %q, key %q", address, allowed, node.DNS, node.Options["private_key"])
	}
	if _, ok := peer["persistent_keepalive_interval"]; ok {
		t.Fatalf("keepalive off kept: %v", peer)
	}
	checkProfile(t, node, false)
}

func TestVLESSFingerprintAndName(t *testing.T) {
	const base = "vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls&fp="
	for fp, want := range map[string]string{
		"Chrome": "chrome", "random": "random", "randomized": "randomized", "randomizednoalpn": "randomized",
	} {
		node, err := importer.ParseVLESS(base + fp + "#Speed 50% off")
		if err != nil {
			t.Fatalf("%s: %v", fp, err)
		}
		utls := node.Options["tls"].(map[string]any)["utls"].(map[string]any)
		if utls["fingerprint"] != want {
			t.Errorf("fp=%s: %v, want %s", fp, utls["fingerprint"], want)
		}
		if node.Name != "Speed 50% off" {
			t.Errorf("name = %q", node.Name)
		}
		checkProfile(t, node, false)
	}
	node, err := importer.ParseSSH("ssh://root:pw@198.51.100.4#a%20b 100%")
	if err != nil || node.Name != "a%20b 100%" {
		t.Fatalf("ssh name %q: %v", node.Name, err)
	}
}

func TestXHTTPDownloadSettingsRejected(t *testing.T) {
	_, err := importer.ParseVLESS(`vless://11111111-2222-3333-4444-555555555555@example.com:443?type=xhttp&security=tls&extra=%7B%22downloadSettings%22%3A%7B%22address%22%3A%22dl.example.com%22%7D%7D`)
	if err == nil || !strings.Contains(err.Error(), "downloadSettings") {
		t.Fatalf("%v", err)
	}
}
