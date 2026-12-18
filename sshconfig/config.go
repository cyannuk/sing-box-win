// Package sshconfig fills sing-box ssh outbounds from OpenSSH's ssh_config
// and known_hosts, the way `ssh <alias>` would connect.
package sshconfig

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxIncludeDepth = 16

// Env describes the user whose OpenSSH files are used. An elevated instance
// gets it from the unelevated one: over-the-shoulder UAC runs as another user.
type Env struct {
	Home string // user profile directory; ~/.ssh lives here
	User string // local user name (%u, default remote user)
	// SystemDir holds ssh_config and ssh_known_hosts for all users
	// (%PROGRAMDATA%\ssh on Windows); empty to skip.
	SystemDir string
}

func (e Env) sshDir() string { return filepath.Join(e.Home, ".ssh") }

// Markers in Config.lines; keywords are lower-case words, so they cannot clash.
const (
	keyFile         = "\x00file"          // a top-level file starts: every host matches again
	keyIncludeBegin = "\x00include-begin" // an included file starts
	keyIncludeEnd   = "\x00include-end"   // it ends: the including block is back
)

type line struct {
	key    string // lower-case keyword or a marker
	values []string
	file   string
	number int
}

// Config is a flattened ssh_config: Include directives are expanded inline
// between markers, so that Lookup follows OpenSSH (readconf.c): an included
// file is read in the state of the including block (nothing in it applies
// when that block does not match, whatever its Host lines say), and that
// state is restored after it. ~/.ssh/config and the system file are read
// independently, each starting with every host matching.
type Config struct {
	lines    []line
	Warnings []string
}

// Load reads ~/.ssh/config and then the system-wide ssh_config. Missing files
// are not an error: an empty config resolves every alias to itself.
func Load(env Env) (*Config, error) {
	c := &Config{}
	c.lines = append(c.lines, line{key: keyFile})
	if err := c.readFile(filepath.Join(env.sshDir(), "config"), env.sshDir(), env, 0); err != nil {
		return nil, err
	}
	if env.SystemDir != "" {
		c.lines = append(c.lines, line{key: keyFile})
		if err := c.readFile(filepath.Join(env.SystemDir, "ssh_config"), env.SystemDir, env, 0); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (c *Config) readFile(path, includeBase string, env Env, depth int) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	number := 0
	for scanner.Scan() {
		number++
		key, values, err := splitLine(scanner.Text())
		if err != nil {
			return fmt.Errorf("%s:%d: %w", path, number, err)
		}
		if key == "" {
			continue
		}
		if key == "include" {
			if depth >= maxIncludeDepth {
				return fmt.Errorf("%s:%d: Include nested too deeply", path, number)
			}
			for _, pattern := range values {
				pattern = expandTilde(pattern, env.Home)
				if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(includeBase, pattern)
				}
				matches, err := filepath.Glob(pattern)
				if err != nil {
					return fmt.Errorf("%s:%d: %w", path, number, err)
				}
				for _, match := range matches {
					c.lines = append(c.lines, line{key: keyIncludeBegin, file: path, number: number})
					if err := c.readFile(match, includeBase, env, depth+1); err != nil {
						return err
					}
					c.lines = append(c.lines, line{key: keyIncludeEnd, file: path, number: number})
				}
			}
			continue
		}
		c.lines = append(c.lines, line{key: key, values: values, file: path, number: number})
	}
	return scanner.Err()
}

// splitLine parses `Keyword value...` or `Keyword=value...` with double
// quoted arguments; it returns an empty key for blank lines and comments.
func splitLine(text string) (string, []string, error) {
	text = strings.TrimSpace(text)
	if text == "" || strings.HasPrefix(text, "#") {
		return "", nil, nil
	}
	end := strings.IndexAny(text, " \t=")
	if end < 0 {
		return strings.ToLower(text), nil, nil
	}
	key := strings.ToLower(text[:end])
	rest := strings.TrimLeft(text[end:], " \t")
	rest = strings.TrimPrefix(rest, "=")
	var values []string
	for rest = strings.TrimSpace(rest); rest != ""; rest = strings.TrimSpace(rest) {
		if strings.HasPrefix(rest, "#") {
			break
		}
		if rest[0] == '"' {
			closing := strings.IndexByte(rest[1:], '"')
			if closing < 0 {
				return "", nil, errors.New("unterminated quote")
			}
			values = append(values, rest[1:closing+1])
			rest = rest[closing+2:]
			continue
		}
		end := strings.IndexAny(rest, " \t")
		if end < 0 {
			end = len(rest)
		}
		values = append(values, rest[:end])
		rest = rest[end:]
	}
	return key, values, nil
}

// Host holds the options that apply to one alias, first value wins.
type Host struct {
	Alias   string
	options map[string][]string
	// IdentityFile may be given several times; all values are kept.
	identityFiles []string
	matchSkipped  bool
}

// Get returns the first value of keyword (lower-case) or "".
func (h *Host) Get(keyword string) string {
	if values := h.options[keyword]; len(values) > 0 {
		return values[0]
	}
	return ""
}

func (h *Host) Values(keyword string) []string { return h.options[keyword] }

func (h *Host) Has(keyword string) bool {
	_, ok := h.options[keyword]
	return ok
}

// Lookup evaluates the config for alias. found reports whether a Host
// pattern other than a bare "*" matched, i.e. the alias is really described.
func (c *Config) Lookup(alias string) (host *Host, found bool) {
	host = &Host{Alias: alias, options: map[string][]string{}}
	active := true // lines before the first Host/Match apply to every host
	// Included files being read: the state to restore after each, and
	// whether it was read from a block that does not match (never-match).
	type includeState struct{ active, never bool }
	var stack []includeState
	never := false
	for _, l := range c.lines {
		switch l.key {
		case keyFile:
			active, never, stack = true, false, nil
			continue
		case keyIncludeBegin:
			stack = append(stack, includeState{active, never})
			never = never || !active
			continue
		case keyIncludeEnd:
			if n := len(stack); n > 0 {
				active, never, stack = stack[n-1].active, stack[n-1].never, stack[:n-1]
			}
			continue
		case "host":
			active = !never && matchHost(alias, l.values)
			if active && !(len(l.values) == 1 && l.values[0] == "*") {
				found = true
			}
			continue
		case "match":
			// Match criteria (exec, localnetwork...) cannot be evaluated
			// outside OpenSSH; such blocks are skipped.
			active = false
			host.matchSkipped = true
			continue
		}
		if !active {
			continue
		}
		if l.key == "identityfile" {
			host.identityFiles = append(host.identityFiles, l.values...)
			continue
		}
		if _, set := host.options[l.key]; !set {
			host.options[l.key] = l.values
		}
	}
	return host, found
}

// matchHost implements OpenSSH Host pattern lists: any negated match
// rejects, otherwise any positive match accepts.
func matchHost(name string, patterns []string) bool {
	matched := false
	for _, pattern := range patterns {
		negated := strings.HasPrefix(pattern, "!")
		pattern = strings.TrimPrefix(pattern, "!")
		if wildcardMatch(strings.ToLower(pattern), strings.ToLower(name)) {
			if negated {
				return false
			}
			matched = true
		}
	}
	return matched
}

// wildcardMatch supports '*' and '?'.
func wildcardMatch(pattern, name string) bool {
	for len(pattern) > 0 {
		switch pattern[0] {
		case '*':
			for i := len(name); i >= 0; i-- {
				if wildcardMatch(pattern[1:], name[i:]) {
					return true
				}
			}
			return false
		case '?':
			if name == "" {
				return false
			}
		default:
			if name == "" || pattern[0] != name[0] {
				return false
			}
		}
		pattern, name = pattern[1:], name[1:]
	}
	return name == ""
}

func expandTilde(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		return filepath.Join(home, path[2:])
	}
	return path
}

// expandTokens expands the ssh_config percent tokens used in paths.
func expandTokens(value string, tokens map[byte]string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '%' {
			b.WriteByte(value[i])
			continue
		}
		if i+1 >= len(value) {
			return "", fmt.Errorf("%q: trailing %%", value)
		}
		i++
		if value[i] == '%' {
			b.WriteByte('%')
			continue
		}
		replacement, ok := tokens[value[i]]
		if !ok {
			return "", fmt.Errorf("%q: unsupported token %%%c", value, value[i])
		}
		b.WriteString(replacement)
	}
	return b.String(), nil
}
