package sshconfig_test

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/cyannuk/sing-box-win/core"
	"github.com/cyannuk/sing-box-win/sshconfig"
)

type fixture struct {
	env     sshconfig.Env
	hostKey string // authorized_keys form of the server key
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newKey(t *testing.T, passphrase string) (privatePEM string, public ssh.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(priv, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block)), sshPub
}

func hashHost(name string) string {
	salt := make([]byte, 20)
	_, _ = rand.Read(salt)
	mac := hmac.New(sha1.New, salt)
	mac.Write([]byte(name))
	return "|1|" + base64.StdEncoding.EncodeToString(salt) + "|" + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func setup(t *testing.T) fixture {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	clientKey, _ := newKey(t, "")
	lockedKey, _ := newKey(t, "secret")
	_, serverKey := newKey(t, "")
	_, otherKey := newKey(t, "")
	_, revokedKey := newKey(t, "")
	authorized := func(k ssh.PublicKey) string { return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) }

	writeFile(t, filepath.Join(sshDir, "id_ed25519"), clientKey)
	writeFile(t, filepath.Join(sshDir, "keys", "vps.key"), clientKey)
	writeFile(t, filepath.Join(sshDir, "locked.key"), lockedKey)
	writeFile(t, filepath.Join(sshDir, "config"), `
# global defaults come first in OpenSSH order only if placed before Host blocks
Include conf.d/*.conf

Host vps-nl nl
    HostName 203.0.113.10
    Port 2222
    User tunnel
    IdentityFile ~/.ssh/missing.key
    IdentityFile ~/.ssh/keys/vps.key
    HostKeyAlgorithms +ssh-rsa
    Ciphers aes256-gcm@openssh.com,chacha20-poly1305@openssh.com

Host hashed
    HostName hashed.example.com

Host locked
    HostName 203.0.113.30
    IdentityFile ~/.ssh/locked.key

Host unknown
    HostName 203.0.113.99

Host jump
    HostName 203.0.113.40
    ProxyJump bastion

Match exec "true"
    User nobody

Host *
    User fallback
    Port 2200
`)
	writeFile(t, filepath.Join(sshDir, "conf.d", "extra.conf"), `
Host extra
    HostName extra.example.com
    Port 22
`)
	writeFile(t, filepath.Join(sshDir, "known_hosts"), strings.Join([]string{
		"[203.0.113.40]:2200 " + authorized(serverKey),
		"[203.0.113.10]:2222 " + authorized(serverKey),
		"@revoked [203.0.113.10]:2222 " + authorized(revokedKey),
		"[203.0.113.10]:2222 " + authorized(revokedKey),
		"garbage line",
		hashHost("[hashed.example.com]:2200") + " " + authorized(otherKey),
		"[203.0.113.30]:2200 " + authorized(serverKey),
		"extra.example.com " + authorized(serverKey),
	}, "\n")+"\n")
	return fixture{
		env:     sshconfig.Env{Home: home, User: "alice"},
		hostKey: authorized(serverKey),
	}
}

func apply(t *testing.T, env sshconfig.Env, outbounds string) (map[string]any, error) {
	t.Helper()
	profile := `{"outbounds": [` + outbounds + `, {"type": "direct", "tag": "direct"}]}`
	result, _, err := sshconfig.Apply([]byte(profile), env)
	if err != nil {
		return nil, err
	}
	if err := core.Check(result); err != nil {
		t.Fatalf("core rejected %s: %v", result, err)
	}
	var decoded struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(result, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded.Outbounds[0], nil
}

func TestFillFromConfig(t *testing.T) {
	f := setup(t)
	out, err := apply(t, f.env, `{"type": "ssh", "tag": "vps-nl"}`)
	if err != nil {
		t.Fatal(err)
	}
	if out["server"] != "203.0.113.10" || out["server_port"] != float64(2222) || out["user"] != "tunnel" {
		t.Errorf("basic fields: %v", out)
	}
	if !strings.HasSuffix(filepath.ToSlash(out["private_key_path"].(string)), ".ssh/keys/vps.key") {
		t.Errorf("identity: %v", out["private_key_path"])
	}
	keys := out["host_key"].([]any)
	if len(keys) != 1 || keys[0] != f.hostKey {
		t.Errorf("host_key must hold only the non-revoked key: %v", keys)
	}
	algos := out["host_key_algorithms"].([]any)
	if algos[len(algos)-1] != "ssh-rsa" || len(algos) < 2 {
		t.Errorf("+ssh-rsa must append to defaults: %v", algos)
	}
	if ciphers := out["cipher"].([]any); len(ciphers) != 2 {
		t.Errorf("cipher: %v", ciphers)
	}
}

func TestProfileWinsAndAlias(t *testing.T) {
	f := setup(t)
	out, err := apply(t, f.env, `{"type": "ssh", "tag": "my-node", "$ssh_host": "nl", "user": "root", "password": "p"}`)
	if err != nil {
		t.Fatal(err)
	}
	if out["user"] != "root" || out["server"] != "203.0.113.10" {
		t.Errorf("%v", out)
	}
	if _, ok := out["$ssh_host"]; ok {
		t.Error("$ssh_host must be removed")
	}
}

func TestHashedKnownHostsIncludeAndDefaults(t *testing.T) {
	f := setup(t)
	out, err := apply(t, f.env, `{"type": "ssh", "tag": "hashed"}`)
	if err != nil {
		t.Fatal(err)
	}
	// Host * supplies User and Port; default identity ~/.ssh/id_ed25519 is used.
	if out["user"] != "fallback" || out["server_port"] != float64(2200) {
		t.Errorf("%v", out)
	}
	if !strings.HasSuffix(filepath.ToSlash(out["private_key_path"].(string)), ".ssh/id_ed25519") {
		t.Errorf("default identity: %v", out["private_key_path"])
	}
	if _, err := apply(t, f.env, `{"type": "ssh", "tag": "extra"}`); err != nil {
		t.Errorf("Include: %v", err)
	}
}

func TestErrors(t *testing.T) {
	f := setup(t)
	for outbound, want := range map[string]string{
		`{"type": "ssh", "tag": "absent"}`:                                    "not found",
		`{"type": "ssh", "tag": "unknown"}`:                                   "no key for [203.0.113.99]:2200 in known_hosts",
		`{"type": "ssh", "tag": "locked"}`:                                    "passphrase",
		`{"type": "ssh", "tag": "x", "$ssh_host": "nl", "server": "1.2.3.4"}`: "mutually exclusive",
	} {
		_, err := apply(t, f.env, outbound)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", outbound, err, want)
		}
	}
	// A passphrase in the profile makes the locked key usable.
	if _, err := apply(t, f.env, `{"type": "ssh", "tag": "locked", "private_key_passphrase": "secret"}`); err != nil {
		t.Errorf("locked with passphrase: %v", err)
	}
	// An explicit host_key replaces the known_hosts lookup.
	if _, err := apply(t, f.env, `{"type": "ssh", "tag": "unknown", "host_key": ["`+f.hostKey+`"]}`); err != nil {
		t.Errorf("explicit host_key: %v", err)
	}
}

func TestUntouched(t *testing.T) {
	f := setup(t)
	profile := []byte("{\n // c\n \"outbounds\": [{\"type\": \"ssh\", \"tag\": \"a\", \"server\": \"h\"}]}")
	result, _, err := sshconfig.Apply(profile, f.env)
	if err != nil || string(result) != string(profile) {
		t.Fatalf("%s %v", result, err)
	}
}

func TestMatchWarning(t *testing.T) {
	f := setup(t)
	_, warnings, err := sshconfig.Apply([]byte(`{"outbounds":[{"type":"ssh","tag":"vps-nl"}]}`), f.env)
	if err != nil || len(warnings) == 0 || !strings.Contains(warnings[0], "Match") {
		t.Fatalf("%v %v", warnings, err)
	}
}

func TestProxyJumpIgnored(t *testing.T) {
	f := setup(t)
	result, warnings, err := sshconfig.Apply([]byte(`{"outbounds":[{"type":"ssh","tag":"jump"}]}`), f.env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(result), `"server":"203.0.113.40"`) || strings.Contains(string(result), "detour") {
		t.Errorf("%s", result)
	}
	found := false
	for _, warning := range warnings {
		found = found || strings.Contains(warning, "ProxyJump ignored")
	}
	if !found {
		t.Errorf("warnings: %v", warnings)
	}
}
