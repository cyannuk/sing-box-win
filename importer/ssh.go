package importer

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// ParseSSH parses ssh://user[:password]@host[:port][?params][#name].
// Supported params: private_key_path, private_key_passphrase, host_key
// (repeatable), client_version.
func ParseSSH(link string) (Node, error) {
	u, err := url.Parse(link)
	if err != nil {
		return Node{}, err
	}
	host := u.Hostname()
	if host == "" {
		return Node{}, errors.New("missing host")
	}
	port := 22
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil || port <= 0 || port > 65535 {
			return Node{}, errors.New("invalid port")
		}
	}
	options := map[string]any{
		"type":        "ssh",
		"server":      host,
		"server_port": port,
	}
	if u.User != nil {
		options["user"] = u.User.Username()
		if password, ok := u.User.Password(); ok {
			options["password"] = password
		}
	}
	query := u.Query()
	setString(options, "private_key_path", query.Get("private_key_path"))
	setString(options, "private_key_passphrase", query.Get("private_key_passphrase"))
	setString(options, "client_version", query.Get("client_version"))
	if keys := query["host_key"]; len(keys) > 0 {
		options["host_key"] = keys
	}
	name := u.Fragment
	if name == "" {
		name = host
	}
	return Node{Name: strings.TrimSpace(name), Options: options}, nil
}

func setString(options map[string]any, key, value string) {
	if value != "" {
		options[key] = value
	}
}
