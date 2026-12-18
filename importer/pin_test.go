package importer_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	stls "github.com/sagernet/sing-box/common/tls"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"

	"github.com/cyannuk/sing-box-win/core"

	"github.com/cyannuk/sing-box-win/importer"
)

type testCert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newCert(t *testing.T, name string, parent *testCert) testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	signer, signerKey := template, key
	if parent == nil {
		template.IsCA, template.BasicConstraintsValid = true, true
		template.KeyUsage = x509.KeyUsageCertSign
	} else {
		template.DNSNames = []string{name}
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return testCert{cert, key}
}

// serveTLS answers TLS handshakes with leaf followed by chain.
func serveTLS(t *testing.T, leaf testCert, chain ...*x509.Certificate) int {
	t.Helper()
	certificate := tls.Certificate{Certificate: [][]byte{leaf.cert.Raw}, PrivateKey: leaf.key}
	for _, c := range chain {
		certificate.Certificate = append(certificate.Certificate, c.Raw)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.(*tls.Conn).Handshake()
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func certHash(cert *x509.Certificate) string {
	hash := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(hash[:])
}

func pinnedNode(t *testing.T, port int, sni, pcs string) importer.Node {
	t.Helper()
	link := "vless://11111111-2222-3333-4444-555555555555@127.0.0.1:" + strconv.Itoa(port) +
		"?type=xhttp&security=tls&alpn=h2%2Chttp%2F1.1&fp=firefox&sni=" + sni + "&pcs=" + pcs + "#pinned"
	node, err := importer.ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	if len(node.CertSHA256) == 0 {
		t.Fatal("pcs not parsed")
	}
	return node
}

func tlsOf(node importer.Node) map[string]any {
	return node.Options["tls"].(map[string]any)
}

// coreHandshake connects to port with the core's own TLS client (uTLS
// included) configured by the node's tls options.
func coreHandshake(t *testing.T, node importer.Node, port int) error {
	t.Helper()
	content, err := json.Marshal(tlsOf(node))
	if err != nil {
		t.Fatal(err)
	}
	options, err := sjson.UnmarshalExtended[option.OutboundTLSOptions](content)
	if err != nil {
		t.Fatal(err)
	}
	ctx := core.Context(context.Background())
	config, err := stls.NewClient(ctx, log.NewNOPFactory().Logger(), "127.0.0.1", options)
	if err != nil {
		return err
	}
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err = stls.ClientHandshake(ctx, conn, config)
	return err
}

func TestResolvePinsLeaf(t *testing.T) {
	ca := newCert(t, "Test CA", nil)
	leaf := newCert(t, "server.test", &ca)
	port := serveTLS(t, leaf, ca.cert)

	// OpenSSL style with colons, among other pins, empty SNI as in the report.
	hash := certHash(leaf.cert)
	var colons []string
	for i := 0; i < len(hash); i += 2 {
		colons = append(colons, strings.ToUpper(hash[i:i+2]))
	}
	node := pinnedNode(t, port, "", strings.Repeat("ab", 32)+","+strings.Join(colons, ":"))
	if err := importer.ResolvePins(context.Background(), &node, nil); err != nil {
		t.Fatal(err)
	}
	if node.CertSHA256 != nil {
		t.Fatal("pins left")
	}
	if name, ok := tlsOf(node)["server_name"]; ok {
		t.Fatalf("server_name %v added for a link without sni", name)
	}
	pins, _ := tlsOf(node)["certificate_public_key_sha256"].([]string)
	if len(pins) != 1 {
		t.Fatalf("tls = %v", tlsOf(node))
	}
	value, err := base64.StdEncoding.DecodeString(pins[0])
	if err != nil {
		t.Fatal(err)
	}
	// The value is what the core checks the server against.
	if err := stls.VerifyPublicKeySHA256([][]byte{value}, [][]byte{leaf.cert.Raw}); err != nil {
		t.Fatal(err)
	}
	checkProfile(t, node, false)
	if err := coreHandshake(t, node, port); err != nil {
		t.Fatalf("core handshake: %v", err)
	}
	// Another server (a different key) is rejected.
	if err := coreHandshake(t, node, serveTLS(t, newCert(t, "server.test", &ca), ca.cert)); err == nil {
		t.Fatal("core accepted another key")
	}
}

func TestResolvePinsCA(t *testing.T) {
	ca := newCert(t, "Test CA", nil)
	leaf := newCert(t, "server.test", &ca)
	port := serveTLS(t, leaf, ca.cert)

	node := pinnedNode(t, port, "server.test", certHash(ca.cert))
	if err := importer.ResolvePins(context.Background(), &node, nil); err != nil {
		t.Fatal(err)
	}
	certs, _ := tlsOf(node)["certificate"].([]string)
	if len(certs) != 1 || tlsOf(node)["certificate_public_key_sha256"] != nil {
		t.Fatalf("tls = %v", tlsOf(node))
	}
	block, _ := pem.Decode([]byte(certs[0]))
	if block == nil || string(block.Bytes) != string(ca.cert.Raw) {
		t.Fatal("certificate is not the pinned CA")
	}
	checkProfile(t, node, false)
	if err := coreHandshake(t, node, port); err != nil {
		t.Fatalf("core handshake: %v", err)
	}
	// A server certified by another CA is rejected.
	otherCA := newCert(t, "Other CA", nil)
	if err := coreHandshake(t, node, serveTLS(t, newCert(t, "server.test", &otherCA), otherCA.cert)); err == nil {
		t.Fatal("core accepted another CA")
	}

	// allowInsecure in the link must not disable the pinned CA.
	insecure := pinnedNode(t, port, "server.test", certHash(ca.cert))
	tlsOf(insecure)["insecure"] = true
	if err := importer.ResolvePins(context.Background(), &insecure, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := tlsOf(insecure)["insecure"]; ok {
		t.Fatalf("insecure kept with a pin: %v", tlsOf(insecure))
	}
	if err := coreHandshake(t, insecure, serveTLS(t, newCert(t, "server.test", &otherCA), otherCA.cert)); err == nil {
		t.Fatal("core accepted another CA with allowInsecure")
	}
}

func TestResolvePinsMismatch(t *testing.T) {
	ca := newCert(t, "Test CA", nil)
	leaf := newCert(t, "server.test", &ca)
	other := newCert(t, "other.test", &ca)
	port := serveTLS(t, leaf) // the CA is not sent

	for _, pcs := range []string{certHash(other.cert), certHash(ca.cert)} {
		node := pinnedNode(t, port, "", pcs)
		err := importer.ResolvePins(context.Background(), &node, nil)
		if err == nil || !strings.Contains(err.Error(), certHash(leaf.cert)) {
			t.Fatalf("err = %v", err)
		}
		if node.CertSHA256 == nil || tlsOf(node)["certificate_public_key_sha256"] != nil {
			t.Fatal("node changed")
		}
	}
}

func TestParsePins(t *testing.T) {
	for _, link := range []string{
		"vless://u@h.test:443?security=tls&pcs=zz",
		"vless://u@h.test:443?security=tls&pcs=abcd",
		"vless://u@h.test:443?security=none&pcs=" + strings.Repeat("ab", 32),
	} {
		if _, err := importer.ParseLink(link); err == nil {
			t.Errorf("%s: accepted", link)
		}
	}
	node, err := importer.ParseLink("vless://u@h.test:443?security=reality&pbk=Ihvbmd7DpGHNrc9nUc8QvXH6jWBkGYM8DWFaPsJ8bU0&pcs=" + strings.Repeat("ab", 32))
	if err != nil || node.CertSHA256 != nil {
		t.Fatalf("reality: %v, %v", node.CertSHA256, err)
	}
}
