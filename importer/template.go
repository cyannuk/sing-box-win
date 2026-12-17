package importer

import (
	"encoding/json"
	"errors"
)

const (
	ProxyTag      = "proxy"
	MixedPort     = 2080
	defaultRemote = "1.1.1.1"
)

// BuildProfile wraps a node into a complete sing-box profile: a mixed proxy
// inbound on 127.0.0.1:2080, optionally a TUN inbound, DNS over the node,
// private addresses routed directly, everything else through the node.
func BuildProfile(node Node, tun bool) ([]byte, error) {
	if len(node.CertSHA256) > 0 {
		return nil, errors.New("pcs pins are not resolved (see ResolvePins)")
	}
	proxy := map[string]any{"tag": ProxyTag}
	for key, value := range node.Options {
		proxy[key] = value
	}

	inbounds := []any{
		map[string]any{
			"type":        "mixed",
			"tag":         "mixed-in",
			"listen":      "127.0.0.1",
			"listen_port": MixedPort,
		},
	}
	if tun {
		inbounds = append(inbounds, map[string]any{
			"type":           "tun",
			"tag":            "tun-in",
			"interface_name": "sing-box",
			"address":        []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
			"auto_route":     true,
			"strict_route":   true,
			"stack":          "mixed",
		})
	}

	remoteDNS := map[string]any{
		"type":   "https",
		"tag":    "dns-remote",
		"server": defaultRemote,
		"detour": ProxyTag,
	}
	if node.DNS != "" {
		remoteDNS = map[string]any{
			"type":   "udp",
			"tag":    "dns-remote",
			"server": node.DNS,
			"detour": ProxyTag,
		}
	}

	profile := map[string]any{
		"log": map[string]any{"level": "info", "timestamp": true},
		"dns": map[string]any{
			"servers": []any{
				remoteDNS,
				map[string]any{"type": "local", "tag": "dns-local"},
			},
			"final":    "dns-remote",
			"strategy": "prefer_ipv4",
		},
		"inbounds": inbounds,
		"outbounds": []any{
			map[string]any{"type": "direct", "tag": "direct"},
			map[string]any{"type": "block", "tag": "block"},
		},
		"route": map[string]any{
			"rules": []any{
				map[string]any{"action": "sniff"},
				map[string]any{"protocol": "dns", "action": "hijack-dns"},
				map[string]any{"ip_is_private": true, "outbound": "direct"},
			},
			"final":                   ProxyTag,
			"auto_detect_interface":   true,
			"default_domain_resolver": "dns-local",
		},
	}
	if node.Endpoint {
		profile["endpoints"] = []any{proxy}
	} else {
		outbounds := profile["outbounds"].([]any)
		profile["outbounds"] = append([]any{proxy}, outbounds...)
	}
	return json.MarshalIndent(profile, "", "  ")
}
