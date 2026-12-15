package core

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type netDialer struct{}

func (netDialer) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, destination.String())
}

func (netDialer) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, net.ErrClosed
}

var _ N.Dialer = netDialer{}

func TestProbeStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write([]byte("blocked by provider")) // a DPI block page
	}))
	defer server.Close()
	ctx := context.Background()
	if _, err := probe(ctx, ctx, netDialer{}, server.URL+"/generate_204"); err != nil {
		t.Fatalf("204: %v", err)
	}
	if _, err := probe(ctx, ctx, netDialer{}, server.URL+"/blocked"); err == nil || !strings.Contains(err.Error(), "HTTP 200") {
		t.Fatalf("block page must fail: %v", err)
	}
	server.Close()
	if _, err := probe(ctx, ctx, netDialer{}, server.URL+"/generate_204"); err == nil {
		t.Fatal("refused connection must fail")
	}
}

func TestProbeTarget(t *testing.T) {
	for profile, want := range map[string]string{
		`{"outbounds":[{"type":"direct","tag":"d"},{"type":"vless","tag":"v","server":"h","server_port":1,"uuid":"bf000d23-0752-40b4-affe-68f7707a9661"}],"route":{"final":"d"}}`: "v",
		`{"outbounds":[{"type":"ssh","tag":"a","server":"h"},{"type":"ssh","tag":"b","server":"h"}],"route":{"final":"b"}}`:                                                       "b",
		`{"outbounds":[{"type":"direct","tag":"d"}],"endpoints":[{"type":"wireguard","tag":"wg","address":["10.0.0.2/32"],"private_key":"x"}]}`:                                   "wg",
		`{"outbounds":[{"type":"direct","tag":"d"},{"type":"block","tag":"b"}]}`:                                                                                                  "",
	} {
		options, err := Parse([]byte(profile))
		if err != nil {
			t.Fatal(err)
		}
		if got := ProbeTarget(options); got != want {
			t.Errorf("%s: got %q, want %q", profile, got, want)
		}
	}
}
