package importer

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// PinTimeout bounds the TLS handshake ResolvePins makes.
const PinTimeout = 10 * time.Second

// parsePins decodes Xray's pinnedPeerCertSha256 ("pcs" in share links):
// comma-separated hex SHA-256 hashes of whole DER certificates, colons
// (OpenSSL style) allowed.
func parsePins(value string) ([][]byte, error) {
	var pins [][]byte
	for _, v := range strings.Split(value, ",") {
		v = strings.ReplaceAll(strings.TrimSpace(v), ":", "")
		if v == "" {
			continue
		}
		hash, err := hex.DecodeString(v)
		if err != nil || len(hash) != sha256.Size {
			return nil, fmt.Errorf("invalid pcs value %q: want a hex SHA-256", v)
		}
		pins = append(pins, hash)
	}
	return pins, nil
}

// DialFunc opens the TCP connection ResolvePins makes its handshake over.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// ResolvePins turns the node's certificate pins (Xray "pcs") into TLS options
// sing-box understands. sing-box pins the leaf's public key rather than a
// whole certificate, and a hash cannot be converted without the certificate
// itself, so the server's chain is fetched with one TLS handshake:
//   - a pinned leaf becomes certificate_public_key_sha256 of its key: the
//     server is trusted by that key alone, as Xray trusts the pinned leaf;
//   - a pinned CA becomes "certificate", the only trusted root, and the chain
//     is still verified against server_name, as in Xray.
//
// The node is left unchanged when no certificate of the chain matches.
// dial may be nil for a direct connection.
func ResolvePins(ctx context.Context, node *Node, dial DialFunc) error {
	if len(node.CertSHA256) == 0 {
		return nil
	}
	tlsOptions, _ := node.Options["tls"].(map[string]any)
	if tlsOptions == nil {
		return errors.New("pcs without TLS")
	}
	server, _ := node.Options["server"].(string)
	port, _ := node.Options["server_port"].(int)
	if server == "" || port == 0 {
		return errors.New("pcs: node has no server")
	}
	serverName, _ := tlsOptions["server_name"].(string)
	if serverName == "" {
		serverName = server // the core does the same
	}
	var alpn []string
	if list, ok := tlsOptions["alpn"].([]string); ok {
		for _, proto := range list {
			if proto != "h3" { // the handshake runs over TCP
				alpn = append(alpn, proto)
			}
		}
	}

	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	address := net.JoinHostPort(server, strconv.Itoa(port))
	raw, err := dial(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("pcs: fetch the certificate of %s: %w", address, err)
	}
	defer raw.Close()
	conn := tls.Client(raw, &tls.Config{
		ServerName:         serverName, // an IP address sends no SNI, as in Xray
		NextProtos:         alpn,
		InsecureSkipVerify: true, // the chain is checked against the pins below
	})
	if err := conn.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("pcs: TLS handshake with %s: %w", address, err)
	}
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return fmt.Errorf("pcs: %s sent no certificate", address)
	}

	converted := make(map[string]any, len(tlsOptions)+1)
	for key, value := range tlsOptions {
		converted[key] = value
	}
	switch leaf, ca := matchPins(certs, node.CertSHA256); {
	case leaf:
		key, err := x509.MarshalPKIXPublicKey(certs[0].PublicKey)
		if err != nil {
			return fmt.Errorf("pcs: %w", err)
		}
		hash := sha256.Sum256(key)
		converted["certificate_public_key_sha256"] = []string{base64.StdEncoding.EncodeToString(hash[:])}
	case ca != nil:
		converted["certificate"] = []string{strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})))}
	default:
		leafHash := sha256.Sum256(certs[0].Raw)
		return fmt.Errorf("pcs: no certificate of %s matches the pin (the server's certificate is %s)", address, hex.EncodeToString(leafHash[:]))
	}

	// The pin replaces allowInsecure: with insecure the core skips the chain
	// check, and a CA pin would verify nothing (a leaf pin is checked anyway).
	delete(converted, "insecure")

	options := make(map[string]any, len(node.Options))
	for key, value := range node.Options {
		options[key] = value
	}
	options["tls"] = converted
	node.Options = options
	node.CertSHA256 = nil
	return nil
}

// matchPins follows Xray: the leaf first, then CA certificates of the chain.
func matchPins(certs []*x509.Certificate, pins [][]byte) (leaf bool, ca *x509.Certificate) {
	pinned := func(cert *x509.Certificate) bool {
		hash := sha256.Sum256(cert.Raw)
		for _, pin := range pins {
			if string(pin) == string(hash[:]) {
				return true
			}
		}
		return false
	}
	if pinned(certs[0]) {
		return true, nil
	}
	for _, cert := range certs[1:] {
		if cert.IsCA && pinned(cert) {
			return false, cert
		}
	}
	return false, nil
}
