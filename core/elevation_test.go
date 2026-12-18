package core_test

import (
	"fmt"
	"testing"

	"github.com/cyannuk/sing-box-win/core"
)

func TestNeedsElevation(t *testing.T) {
	const wireguard = `{"type": "wireguard", "tag": "wg", %s"address": ["10.0.0.2/32"],
		"private_key": "cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU=",
		"peers": [{"address": "203.0.113.1", "port": 51820, "allowed_ips": ["0.0.0.0/0"],
			"public_key": "cGxhY2Vob2xkZXJwbGFjZWhvbGRlcnBsYWNlaG9sZGU="}]}`
	for _, c := range []struct {
		name, profile string
		want          bool
	}{
		{"mixed only", `{"inbounds": [{"type": "mixed", "listen_port": 2080}]}`, false},
		{"tun system", `{"inbounds": [{"type": "tun", "address": ["172.19.0.1/30"], "stack": "system"}]}`, true},
		{"tun gvisor", `{"inbounds": [{"type": "tun", "address": ["172.19.0.1/30"], "stack": "gvisor"}]}`, true},
		{"userspace wireguard", `{"endpoints": [` + fmt.Sprintf(wireguard, "") + `]}`, false},
		{"system wireguard", `{"endpoints": [` + fmt.Sprintf(wireguard, `"system": true, `) + `]}`, true},
	} {
		options, err := core.Parse([]byte(c.profile))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := core.NeedsElevation(options); got != c.want {
			t.Errorf("%s: NeedsElevation = %v, want %v", c.name, got, c.want)
		}
	}
}
