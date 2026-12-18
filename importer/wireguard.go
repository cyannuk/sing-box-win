package importer

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// DefaultMTU replaces a missing MTU or the WireGuard default 1420: the AWG
// junk/padding and the TUN in front of the endpoint need headroom
// (sing-box-lx docs-lx/amneziawg-explained.md §5, §7).
const DefaultMTU = 1280

// awgKeys maps awg.conf keys (lower-cased) to sing-box-lx endpoint fields and
// their JSON kind.
var awgKeys = map[string]struct {
	field string
	kind  byte // 'u' uint, 'r' number-or-range, 's' string, 'b' bool
}{
	"jc": {"jc", 'u'}, "jmin": {"jmin", 'u'}, "jmax": {"jmax", 'u'},
	"s1": {"s1", 'u'}, "s2": {"s2", 'u'}, "s3": {"s3", 'u'}, "s4": {"s4", 'u'},
	"h1": {"h1", 'r'}, "h2": {"h2", 'r'}, "h3": {"h3", 'r'}, "h4": {"h4", 'r'},
	"i1": {"i1", 's'}, "i2": {"i2", 's'}, "i3": {"i3", 's'}, "i4": {"i4", 's'}, "i5": {"i5", 's'},
	"id": {"id", 's'}, "ip": {"ip", 's'}, "ib": {"ib", 's'},
	"headerprotectionkey":    {"header_protection_key", 's'},
	"contentpaddingaddition": {"content_padding_addition", 'r'},
	"rekeyaftertime":         {"rekey_after_time", 'r'},
	"rekeytimeout":           {"rekey_timeout", 'r'},
	"rejectaftertime":        {"reject_after_time", 'r'},
	"keepalivetimeout":       {"keepalive_timeout", 'r'},
	"maxhandshakeattempts":   {"max_handshake_attempts", 'r'},
	"randomtrailers":         {"random_trailers", 'b'},
	"disablecookies":         {"disable_cookies", 'b'},
}

// Keys of wg-quick/awg-quick that only the server or the OS-level tool uses.
var ignoredInterfaceKeys = map[string]bool{
	"listenport": true, "table": true, "preup": true, "postup": true, "predown": true,
	"postdown": true, "saveconfig": true, "fwmark": true, "advancedsecurity": true,
	// AmneziaWG 1.5 junk packets: no counterpart in the core.
	"j1": true, "j2": true, "j3": true, "itime": true,
}

// ParseWireGuard parses a wg-quick / awg-quick .conf with exactly one peer.
func ParseWireGuard(text string) (Node, error) {
	endpoint := map[string]any{"type": "wireguard"}
	var (
		peers   []map[string]any
		peer    map[string]any
		section string
		dns     string
		name    string
	)
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			if strings.HasPrefix(line, "# Name") || strings.HasPrefix(line, "#Name") {
				if _, v, ok := strings.Cut(line, "="); ok {
					name = strings.TrimSpace(v)
				}
			}
			continue
		}
		if comment := strings.IndexByte(line, '#'); comment >= 0 { // as wg-quick: ${line%%\#*}
			line = strings.TrimSpace(line[:comment])
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.Trim(line, "[] "))
			if section == "peer" {
				peer = map[string]any{}
				peers = append(peers, peer)
			} else if section != "interface" {
				return Node{}, fmt.Errorf("line %d: unknown section [%s]", lineNo, section)
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return Node{}, fmt.Errorf("line %d: expected key = value", lineNo)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		var err error
		switch section {
		case "interface":
			err = parseInterfaceKey(endpoint, key, value, &dns)
		case "peer":
			err = parsePeerKey(peer, key, value)
		default:
			err = errors.New("key outside of a section")
		}
		if err != nil {
			return Node{}, fmt.Errorf("line %d (%s): %w", lineNo, key, err)
		}
	}
	if endpoint["private_key"] == nil {
		return Node{}, errors.New("[Interface] PrivateKey is missing")
	}
	if endpoint["address"] == nil {
		return Node{}, errors.New("[Interface] Address is missing")
	}
	if len(peers) != 1 {
		return Node{}, fmt.Errorf("expected one [Peer], found %d", len(peers))
	}
	if peers[0]["public_key"] == nil || peers[0]["address"] == nil {
		return Node{}, errors.New("[Peer] PublicKey and Endpoint are required")
	}
	if peers[0]["allowed_ips"] == nil {
		peers[0]["allowed_ips"] = []string{"0.0.0.0/0", "::/0"}
	}
	if mtu, _ := endpoint["mtu"].(int); mtu == 0 || mtu == 1420 {
		endpoint["mtu"] = DefaultMTU
	}
	endpoint["peers"] = peers
	if name == "" {
		name = fmt.Sprint(peers[0]["address"])
	}
	return Node{Name: name, Endpoint: true, Options: endpoint, DNS: dns}, nil
}

func parseInterfaceKey(endpoint map[string]any, key, value string, dns *string) error {
	switch key {
	case "privatekey":
		endpoint["private_key"] = value
	case "address":
		prefixes, err := parsePrefixList(value)
		if err != nil {
			return err
		}
		existing, _ := endpoint["address"].([]string) // repeated lines add up, as in wg-quick
		endpoint["address"] = append(existing, prefixes...)
	case "mtu":
		mtu, err := strconv.Atoi(value)
		if err != nil || mtu < 576 || mtu > 65535 {
			return errors.New("invalid MTU")
		}
		endpoint["mtu"] = mtu
	case "dns":
		for _, server := range splitList(value) {
			if *dns == "" && net.ParseIP(server) != nil { // the first address of all DNS lines
				*dns = server
				break
			}
		}
	default:
		if spec, ok := awgKeys[key]; ok {
			converted, err := convertAWG(spec.kind, value)
			if err != nil {
				return err
			}
			endpoint[spec.field] = converted
			return nil
		}
		if _, ok := ignoredInterfaceKeys[key]; ok {
			return nil
		}
		return errors.New("unknown key")
	}
	return nil
}

func parsePeerKey(peer map[string]any, key, value string) error {
	switch key {
	case "publickey":
		peer["public_key"] = value
	case "presharedkey":
		peer["pre_shared_key"] = value
	case "allowedips":
		prefixes, err := parsePrefixList(value)
		if err != nil {
			return err
		}
		existing, _ := peer["allowed_ips"].([]string)
		peer["allowed_ips"] = append(existing, prefixes...)
	case "endpoint":
		host, portText, err := net.SplitHostPort(value)
		if err != nil {
			return err
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port <= 0 || port > 65535 {
			return errors.New("invalid port")
		}
		peer["address"] = host
		peer["port"] = port
	case "persistentkeepalive":
		if strings.EqualFold(value, "off") {
			delete(peer, "persistent_keepalive_interval")
			return nil
		}
		converted, err := convertAWG('r', value)
		if err != nil {
			return err
		}
		peer["persistent_keepalive_interval"] = converted
	default:
		return errors.New("unknown key")
	}
	return nil
}

func convertAWG(kind byte, value string) (any, error) {
	switch kind {
	case 'u':
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return nil, errors.New("expected an unsigned number")
		}
		return n, nil
	case 'r':
		if n, err := strconv.ParseUint(value, 10, 32); err == nil {
			return n, nil
		}
		low, high, ok := strings.Cut(value, "-")
		if !ok {
			return nil, errors.New("expected a number or N-M range")
		}
		a, errA := strconv.ParseUint(strings.TrimSpace(low), 10, 32)
		b, errB := strconv.ParseUint(strings.TrimSpace(high), 10, 32)
		if errA != nil || errB != nil || a > b {
			return nil, errors.New("invalid N-M range")
		}
		return fmt.Sprintf("%d-%d", a, b), nil
	case 'b':
		switch strings.ToLower(value) {
		case "on", "true", "1", "yes":
			return true, nil
		case "off", "false", "0", "no":
			return false, nil
		}
		return nil, errors.New("expected on/off")
	default:
		return value, nil
	}
}

func parsePrefixList(value string) ([]string, error) {
	var result []string
	for _, item := range splitList(value) {
		if !strings.Contains(item, "/") {
			ip := net.ParseIP(item)
			if ip == nil {
				return nil, fmt.Errorf("invalid address %q", item)
			}
			if ip.To4() != nil {
				item += "/32"
			} else {
				item += "/128"
			}
		}
		if _, _, err := net.ParseCIDR(item); err != nil {
			return nil, fmt.Errorf("invalid prefix %q", item)
		}
		result = append(result, item)
	}
	if len(result) == 0 {
		return nil, errors.New("empty list")
	}
	return result, nil
}

func splitList(value string) []string {
	var result []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return result
}
