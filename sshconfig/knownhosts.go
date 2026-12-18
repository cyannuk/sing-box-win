package sshconfig

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

// knownHostName is how OpenSSH writes a host into known_hosts.
func knownHostName(host string, port int) string {
	if port == 22 {
		return host
	}
	return "[" + host + "]:" + strconv.Itoa(port)
}

// hostKeys returns the keys known for host:port in the given files, in
// authorized_keys format. Revoked keys are removed; @cert-authority lines
// are ignored (the core can only pin plain host keys).
func hostKeys(files []string, host string, port int) ([]string, error) {
	// Hashed entries are HMACs of the lowercase name, as ssh writes them.
	name := knownHostName(strings.ToLower(host), port)
	var keys []ssh.PublicKey
	var revoked []ssh.PublicKey
	for _, path := range files {
		content, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for rest := content; len(rest) > 0; {
			marker, hosts, key, _, next, err := ssh.ParseKnownHosts(rest)
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				// Skip a malformed line the way OpenSSH does.
				if i := strings.IndexByte(string(rest), '\n'); i >= 0 {
					rest = rest[i+1:]
					continue
				}
				break
			}
			rest = next
			if !knownHostsMatch(hosts, name) {
				continue
			}
			switch marker {
			case "revoked":
				revoked = append(revoked, key)
			case "cert-authority":
			default:
				keys = append(keys, key)
			}
		}
	}
	var result []string
	for _, key := range keys {
		if isRevoked(key, revoked) || containsKey(result, key) {
			continue
		}
		result = append(result, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))))
	}
	return result, nil
}

func knownHostsMatch(patterns []string, name string) bool {
	matched := false
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "|1|") {
			if hashedMatch(pattern, name) {
				matched = true
			}
			continue
		}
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

// hashedMatch checks a HashKnownHosts entry: |1|base64(salt)|base64(HMAC-SHA1(salt, name)).
func hashedMatch(entry, name string) bool {
	parts := strings.Split(entry, "|")
	if len(parts) != 4 {
		return false
	}
	salt, err1 := base64.StdEncoding.DecodeString(parts[2])
	sum, err2 := base64.StdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	mac := hmac.New(sha1.New, salt)
	mac.Write([]byte(name))
	return hmac.Equal(mac.Sum(nil), sum)
}

func isRevoked(key ssh.PublicKey, revoked []ssh.PublicKey) bool {
	for _, r := range revoked {
		if string(r.Marshal()) == string(key.Marshal()) {
			return true
		}
	}
	return false
}

func containsKey(list []string, key ssh.PublicKey) bool {
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	for _, existing := range list {
		if existing == line {
			return true
		}
	}
	return false
}
