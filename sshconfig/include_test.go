package sshconfig_test

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/cyannuk/sing-box-win/sshconfig"
)

// Include follows OpenSSH's readconf.c: an included file is read in the
// state of the including block and that state is restored after it; the
// user's and the system's files are independent.
func TestIncludeBlockState(t *testing.T) {
	home, system := t.TempDir(), t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	writeFile(t, filepath.Join(sshDir, "config"), `
Host other
    Include extra
Host web
    HostName web.example.com
    Include orb
    User alice
Host last
    Port 1
`)
	writeFile(t, filepath.Join(sshDir, "extra"), "Host *\n    Port 2200\n")
	writeFile(t, filepath.Join(sshDir, "orb"), "Host orb\n    Port 32222\n")
	writeFile(t, filepath.Join(system, "ssh_config"), "Ciphers aes256-gcm@openssh.com\n")
	config, err := sshconfig.Load(sshconfig.Env{Home: home, User: "u", SystemDir: system})
	if err != nil {
		t.Fatal(err)
	}
	web, _ := config.Lookup("web")
	if web.Get("port") != "" || web.Get("user") != "alice" || web.Get("ciphers") != "aes256-gcm@openssh.com" {
		t.Errorf("web: port %q, user %q, ciphers %q", web.Get("port"), web.Get("user"), web.Get("ciphers"))
	}
	orb, _ := config.Lookup("orb")
	if orb.Get("port") != "" || orb.Get("user") != "" {
		t.Errorf("orb: port %q, user %q", orb.Get("port"), orb.Get("user"))
	}
	// An Include at the top applies to every host, Host blocks inside it too.
	writeFile(t, filepath.Join(sshDir, "config"), "Include orb\nUser alice\n")
	config, _ = sshconfig.Load(sshconfig.Env{Home: home, User: "u"})
	orb, _ = config.Lookup("orb")
	if orb.Get("port") != "32222" || orb.Get("user") != "alice" {
		t.Errorf("top-level include: port %q, user %q", orb.Get("port"), orb.Get("user"))
	}
}

// known_hosts is searched for HostKeyAlias without the port, and for the
// lowercase name, as OpenSSH writes hashed entries.
func TestKnownHostsAliasAndCase(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	clientKey, _ := newKey(t, "")
	_, serverKey := newKey(t, "")
	authorized := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(serverKey)))
	writeFile(t, filepath.Join(sshDir, "id_ed25519"), clientKey)
	writeFile(t, filepath.Join(sshDir, "config"), `
Host aliased
    HostName 203.0.113.50
    Port 2222
    HostKeyAlias KeyAlias
Host upper
    HostName Upper.Example.COM
`)
	writeFile(t, filepath.Join(sshDir, "known_hosts"),
		"keyalias "+authorized+"\n"+hashHost("upper.example.com")+" "+authorized+"\n")
	env := sshconfig.Env{Home: home, User: "u"}
	for _, tag := range []string{"aliased", "upper"} {
		out, err := apply(t, env, `{"type": "ssh", "tag": "`+tag+`"}`)
		if err != nil {
			t.Fatalf("%s: %v", tag, err)
		}
		if keys, _ := out["host_key"].([]any); len(keys) != 1 || keys[0] != authorized {
			t.Errorf("%s: host_key %v", tag, out["host_key"])
		}
	}
}
