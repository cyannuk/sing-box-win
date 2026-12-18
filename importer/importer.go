// Package importer turns share links and WireGuard/AmneziaWG .conf files into
// sing-box outbounds/endpoints and wraps them into a complete profile.
package importer

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Node is one imported server.
type Node struct {
	// Name is a human readable name (link fragment, file name...).
	Name string
	// Endpoint is true for wireguard (goes to "endpoints"), false for outbounds.
	Endpoint bool
	// Options is the outbound/endpoint object without "tag".
	Options map[string]any
	// DNS is the resolver the node suggests (WireGuard [Interface] DNS), may be empty.
	DNS string
	// CertSHA256 are certificate pins from the link (Xray "pcs"), which
	// sing-box cannot express; ResolvePins converts them using the server's
	// certificate chain. A node with pins must be resolved before use.
	CertSHA256 [][]byte
}

// Result is what a piece of imported text contained.
type Result struct {
	Nodes []Node
	// Profile is set when the text was a complete sing-box JSON config.
	Profile []byte
	// Skipped lists lines that were not recognized, with reasons.
	Skipped []string
}

// Parse recognizes a full JSON profile, a WireGuard/AmneziaWG .conf, or one
// or more share links (one per line).
func Parse(text string) (Result, error) {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if text == "" {
		return Result{}, errors.New("nothing to import")
	}
	if strings.HasPrefix(text, "{") {
		var probe map[string]any
		if err := json.Unmarshal([]byte(text), &probe); err != nil {
			return Result{}, fmt.Errorf("invalid JSON: %w", err)
		}
		return Result{Profile: []byte(text)}, nil
	}
	if strings.Contains(strings.ToLower(text), "[interface]") {
		node, err := ParseWireGuard(text)
		if err != nil {
			return Result{}, err
		}
		return Result{Nodes: []Node{node}}, nil
	}
	var result Result
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		node, err := ParseLink(line)
		if err != nil {
			result.Skipped = append(result.Skipped, fmt.Sprintf("%s: %v", shorten(line), err))
			continue
		}
		result.Nodes = append(result.Nodes, node)
	}
	if len(result.Nodes) == 0 {
		if len(result.Skipped) > 0 {
			return result, errors.New(strings.Join(result.Skipped, "\n"))
		}
		return result, errors.New("nothing to import")
	}
	return result, nil
}

// ParseLink parses a single share link.
func ParseLink(link string) (Node, error) {
	scheme, _, ok := strings.Cut(link, "://")
	if !ok {
		return Node{}, errors.New("not a link")
	}
	switch strings.ToLower(scheme) {
	case "vless":
		return ParseVLESS(link)
	case "ssh":
		return ParseSSH(link)
	default:
		return Node{}, fmt.Errorf("unsupported scheme %q", scheme)
	}
}

func shorten(s string) string {
	if len(s) > 48 {
		return s[:45] + "..."
	}
	return s
}

// splitName cuts the #name fragment off a share link. Providers often leave
// it unescaped ("50% off"), which url.Parse rejects, so it is decoded here,
// falling back to the text as is.
func splitName(link string) (rest, name string) {
	rest, fragment, _ := strings.Cut(link, "#")
	if decoded, err := url.PathUnescape(fragment); err == nil {
		fragment = decoded
	}
	return rest, strings.TrimSpace(fragment)
}
