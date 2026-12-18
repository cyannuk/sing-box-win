package sshconfig

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/common/json/badjson"
	"golang.org/x/crypto/ssh"
)

// HostKey is the profile key naming the ssh_config alias when it differs
// from the outbound tag. It is removed before the profile reaches the core.
const HostKey = "$ssh_host"

// Apply fills every ssh outbound that has no "server" from ssh_config:
// server, server_port, user, private_key_path, host_key (from known_hosts)
// and algorithm lists. Fields set in the profile win. Content without such
// outbounds is returned unchanged.
func Apply(content []byte, env Env) ([]byte, []string, error) {
	if !bytes.Contains(content, []byte(`"ssh"`)) && !bytes.Contains(content, []byte(HostKey)) {
		return content, nil, nil
	}
	value, err := badjson.Decode(context.Background(), content)
	if err != nil {
		return nil, nil, err
	}
	root, ok := value.(*badjson.JSONObject)
	if !ok {
		return content, nil, nil
	}
	rawOutbounds, _ := root.Get("outbounds")
	outbounds, _ := rawOutbounds.(badjson.JSONArray)
	var (
		config   *Config
		warnings []string
		changed  bool
	)
	for i, item := range outbounds {
		outbound, ok := item.(*badjson.JSONObject)
		if !ok {
			continue
		}
		outboundType, _ := getString(outbound, "type")
		alias, hasAlias := getString(outbound, HostKey)
		if outboundType != "ssh" || (outbound.ContainsKey("server") && !hasAlias) {
			continue
		}
		tag, _ := getString(outbound, "tag")
		where := fmt.Sprintf("outbounds[%d] %q", i, tag)
		if outbound.ContainsKey("server") {
			return nil, nil, fmt.Errorf("%s: %s and server are mutually exclusive", where, HostKey)
		}
		if !hasAlias {
			alias = tag
		}
		if alias == "" {
			return nil, nil, fmt.Errorf("%s: no server, no tag and no %s to look up in ssh config", where, HostKey)
		}
		if config == nil {
			config, err = Load(env)
			if err != nil {
				return nil, nil, fmt.Errorf("ssh config: %w", err)
			}
		}
		fields, hostWarnings, err := resolve(config, env, alias, outbound)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: ssh config Host %q: %w", where, alias, err)
		}
		warnings = append(warnings, hostWarnings...)
		for _, field := range fields {
			if !outbound.ContainsKey(field.key) {
				outbound.Put(field.key, field.value)
			}
		}
		outbound.Remove(HostKey)
		changed = true
	}
	if !changed {
		return content, warnings, nil
	}
	result, err := json.Marshal(root)
	return result, warnings, err
}

type field struct {
	key   string
	value any
}

func resolve(config *Config, env Env, alias string, outbound *badjson.JSONObject) ([]field, []string, error) {
	host, found := config.Lookup(alias)
	if !found {
		return nil, nil, errors.New("not found in " + filepath.Join(env.sshDir(), "config"))
	}
	var warnings []string
	if host.matchSkipped {
		warnings = append(warnings, "ssh config: Match blocks are not supported and were skipped")
	}
	// ProxyJump/ProxyCommand are ignored: the outbound connects to HostName
	// directly (use detour in the profile to chain outbounds).
	for keyword, name := range map[string]string{"proxyjump": "ProxyJump", "proxycommand": "ProxyCommand"} {
		if value := host.Get(keyword); value != "" && !strings.EqualFold(value, "none") {
			warnings = append(warnings, fmt.Sprintf("ssh config Host %q: %s ignored, connecting to %s directly", alias, name, hostOrAlias(host, alias)))
		}
	}

	hostname := host.Get("hostname")
	if hostname == "" {
		hostname = alias
	}
	hostname, err := expandTokens(hostname, map[byte]string{'h': alias})
	if err != nil {
		return nil, nil, err
	}
	port := 22
	if value := host.Get("port"); value != "" {
		port, err = strconv.Atoi(value)
		if err != nil || port <= 0 || port > 65535 {
			return nil, nil, fmt.Errorf("invalid Port %q", value)
		}
	}
	user := host.Get("user")
	if user == "" {
		user = env.User
	}
	localHost, _ := os.Hostname()
	tokens := map[byte]string{
		'd': env.Home, 'u': env.User, 'h': hostname, 'p': strconv.Itoa(port),
		'r': user, 'n': alias, 'l': localHost, 'L': strings.Split(localHost, ".")[0],
	}

	fields := []field{
		{"server", hostname},
		{"server_port", port},
	}
	if user != "" {
		fields = append(fields, field{"user", user})
	}

	// Private key: only when the profile does not bring its own credentials.
	hasKey := outbound.ContainsKey("private_key") || outbound.ContainsKey("private_key_path")
	if !hasKey && !strings.EqualFold(host.Get("pubkeyauthentication"), "no") {
		keyPath, err := pickIdentity(host, env, tokens)
		if err != nil {
			return nil, nil, err
		}
		if keyPath != "" {
			if encrypted(keyPath) && !outbound.ContainsKey("private_key_passphrase") {
				return nil, nil, fmt.Errorf("%s is protected by a passphrase: set private_key_passphrase in the profile (ssh-agent is not supported)", keyPath)
			}
			fields = append(fields, field{"private_key_path", keyPath})
			hasKey = true
		}
	}
	if !hasKey && !outbound.ContainsKey("password") {
		return nil, nil, errors.New("no private key (IdentityFile or ~/.ssh/id_*) and no password in the profile")
	}

	// Host key pinning: without host_key the core accepts any server key.
	if !outbound.ContainsKey("host_key") {
		files, err := knownHostsFiles(host, env, tokens)
		if err != nil {
			return nil, nil, err
		}
		// OpenSSH lowercases the name, and takes HostKeyAlias as written,
		// without the port (get_hostfile_hostname_ipaddr).
		lookupName, lookupPort := strings.ToLower(hostname), port
		if keyAlias := host.Get("hostkeyalias"); keyAlias != "" {
			lookupName, lookupPort = strings.ToLower(keyAlias), 22
		}
		keys, err := hostKeys(files, lookupName, lookupPort)
		if err != nil {
			return nil, nil, err
		}
		if len(keys) == 0 {
			return nil, nil, fmt.Errorf("no key for %s in known_hosts (%s): connect once with `ssh %s` to record it, or set host_key in the profile",
				knownHostName(lookupName, lookupPort), strings.Join(files, ", "), alias)
		}
		fields = append(fields, field{"host_key", keys})
	}

	defaults := ssh.SupportedAlgorithms()
	for _, algorithm := range []struct {
		keyword, field string
		defaults       []string
	}{
		{"hostkeyalgorithms", "host_key_algorithms", defaults.HostKeys},
		{"ciphers", "cipher", defaults.Ciphers},
		{"macs", "mac", defaults.MACs},
		{"kexalgorithms", "kex_algorithm", defaults.KeyExchanges},
	} {
		if value := strings.Join(host.Values(algorithm.keyword), ","); value != "" {
			fields = append(fields, field{algorithm.field, algorithmList(value, algorithm.defaults)})
		}
	}
	return fields, warnings, nil
}

func hostOrAlias(host *Host, alias string) string {
	if hostname := host.Get("hostname"); hostname != "" {
		return hostname
	}
	return alias
}

var defaultIdentities = []string{"id_rsa", "id_ecdsa", "id_ecdsa_sk", "id_ed25519", "id_ed25519_sk", "id_dsa"}

// pickIdentity returns the first existing IdentityFile (or default key);
// the core supports a single key per outbound.
func pickIdentity(host *Host, env Env, tokens map[byte]string) (string, error) {
	configured := len(host.identityFiles) > 0
	candidates := host.identityFiles
	if !configured {
		for _, name := range defaultIdentities {
			candidates = append(candidates, filepath.Join(env.sshDir(), name))
		}
	}
	var tried []string
	for _, candidate := range candidates {
		if strings.EqualFold(candidate, "none") {
			continue
		}
		path, err := expandTokens(expandTilde(candidate, env.Home), tokens)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(env.Home, path) // OpenSSH resolves relative to the home directory
		}
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
		tried = append(tried, path)
	}
	if configured && len(tried) > 0 {
		return "", fmt.Errorf("IdentityFile not found: %s", strings.Join(tried, ", "))
	}
	return "", nil
}

func encrypted(path string) bool {
	content, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_, err = ssh.ParsePrivateKey(content)
	var missing *ssh.PassphraseMissingError
	return errors.As(err, &missing)
}

func knownHostsFiles(host *Host, env Env, tokens map[byte]string) ([]string, error) {
	var files []string
	user := host.Values("userknownhostsfile")
	if len(user) == 0 {
		user = []string{"~/.ssh/known_hosts", "~/.ssh/known_hosts2"}
	}
	global := host.Values("globalknownhostsfile")
	if len(global) == 0 && env.SystemDir != "" {
		global = []string{filepath.Join(env.SystemDir, "ssh_known_hosts")}
	}
	for _, value := range append(slices.Clone(user), global...) {
		if strings.EqualFold(value, "none") {
			continue
		}
		path, err := expandTokens(expandTilde(value, env.Home), tokens)
		if err != nil {
			return nil, err
		}
		files = append(files, path)
	}
	return files, nil
}

// algorithmList applies OpenSSH's list modifiers: "+a,b" appends to the
// defaults, "-a,b" removes from them, "^a,b" puts them first.
func algorithmList(value string, defaults []string) []string {
	if value == "" {
		return nil
	}
	modifier := value[0]
	if modifier != '+' && modifier != '-' && modifier != '^' {
		return splitComma(value)
	}
	list := splitComma(value[1:])
	switch modifier {
	case '+':
		result := slices.Clone(defaults)
		for _, item := range list {
			if !slices.Contains(result, item) {
				result = append(result, item)
			}
		}
		return result
	case '-':
		var result []string
		for _, item := range defaults {
			if !matchAny(item, list) {
				result = append(result, item)
			}
		}
		return result
	default: // '^'
		result := slices.Clone(list)
		for _, item := range defaults {
			if !slices.Contains(result, item) {
				result = append(result, item)
			}
		}
		return result
	}
}

func matchAny(item string, patterns []string) bool {
	for _, pattern := range patterns {
		if wildcardMatch(pattern, item) {
			return true
		}
	}
	return false
}

func splitComma(value string) []string {
	var result []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return result
}

func getString(object *badjson.JSONObject, key string) (string, bool) {
	raw, ok := object.Get(key)
	if !ok {
		return "", false
	}
	value, isString := raw.(string)
	return value, isString
}
