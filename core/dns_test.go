package core

import "testing"

// The DNS block from the user's configuration: DNS over HTTP/3, FakeIP,
// an evaluate rule and a match_response rule over a rule set.
const dnsProfile = `{
  "dns": {
    "servers": [
      {"type": "h3", "tag": "direct-dns", "server": "1.1.1.1"},
      {"type": "quic", "tag": "doq", "server": "94.140.14.14"},
      {"type": "fakeip", "tag": "fake-dns", "inet4_range": "198.18.0.0/15"}
    ],
    "rules": [
      {"action": "evaluate", "server": "direct-dns"},
      {"rule_set": ["custom-rules"], "match_response": true, "action": "route", "server": "fake-dns"}
    ],
    "strategy": "ipv4_only"
  },
  "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 2080}],
  "outbounds": [{"type": "direct", "tag": "direct"}],
  "route": {
    "rule_set": [
      {"type": "inline", "tag": "custom-rules", "rules": [{"ip_cidr": ["203.0.113.0/24"]}]}
    ],
    "rules": [{"action": "sniff"}, {"protocol": "dns", "action": "hijack-dns"}],
    "default_domain_resolver": "direct-dns"
  }
}`

func TestDNSProfile(t *testing.T) {
	if err := Check([]byte(dnsProfile)); err != nil {
		t.Fatal(err)
	}
}
