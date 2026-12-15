package core

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/option"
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

func freePort(t *testing.T) int {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func TestProbeTargets(t *testing.T) {
	runner := NewRunner(NewLogBuffer(16))
	if _, _, err := runner.ProbeTargets(nil, nil); err == nil {
		t.Fatal("stopped core must fail")
	}
	port := freePort(t)
	options, err := Parse([]byte(fmt.Sprintf(`{
	  "log": {"level": "error"},
	  "inbounds": [
	    {"type": "mixed", "tag": "m", "listen": "127.0.0.1", "listen_port": %d, "users": [{"username": "u", "password": "p"}]},
	    {"type": "direct", "tag": "fwd", "listen": "127.0.0.1", "listen_port": %d, "override_address": "127.0.0.1", "override_port": 1}
	  ],
	  "outbounds": [
	    {"type": "direct", "tag": "d"},
	    {"type": "ssh", "tag": "s1", "server": "127.0.0.1", "password": "x"}
	  ],
	  "route": {"final": "d"}
	}`, port, freePort(t))))
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start("p", options); err != nil {
		t.Fatal(err)
	}
	defer runner.Stop()

	targets, skipped, err := runner.ProbeTargets([]string{"s1", "d", "x"}, []string{"m", "fwd", "none"})
	want := []ProbeTarget{{Tag: "s1"}, {Tag: "d"}, {Inbound: true, Tag: "m"}}
	if err != nil || !reflect.DeepEqual(targets, want) {
		t.Fatalf("targets: %v %v", targets, err)
	}
	if len(skipped) != 3 || !strings.Contains(skipped[0], `outbound "x"`) ||
		!strings.Contains(skipped[1], "direct inbound is not supported") || !strings.Contains(skipped[2], "not in the profile") {
		t.Fatalf("skipped: %q", skipped)
	}
	if targets, skipped, _ := runner.ProbeTargets(nil, nil); targets != nil || skipped != nil {
		t.Fatalf("nothing to check: %v %v", targets, skipped)
	}

	// Through the mixed inbound (SOCKS5 with its user) and routing to direct.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	runner.mu.Lock()
	coreCtx, running := runner.ctx, runner.options
	runner.mu.Unlock()
	dialer, err := inboundDialer(running, "m")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := probe(context.Background(), coreCtx, dialer, server.URL+"/generate_204"); err != nil {
		t.Fatalf("probe through mixed: %v", err)
	}
	// Wrong credentials are rejected by the inbound.
	running.Inbounds[0].Options.(*option.HTTPMixedInboundOptions).Users[0].Password = "wrong"
	dialer, _ = inboundDialer(running, "m")
	if _, err := probe(context.Background(), coreCtx, dialer, server.URL+"/generate_204"); err == nil {
		t.Fatal("wrong password must fail")
	}
}

func TestTunWithoutAutoRoute(t *testing.T) {
	options, err := Parse([]byte(`{"inbounds": [{"type": "tun", "tag": "t", "address": ["172.19.0.1/30"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inboundDialer(options, "t"); err == nil || !strings.Contains(err.Error(), "auto_route") {
		t.Fatalf("%v", err)
	}
	options.Inbounds[0].Options.(*option.TunInboundOptions).AutoRoute = true
	if dialer, err := inboundDialer(options, "t"); err != nil || dialer != N.SystemDialer {
		t.Fatalf("%v %v", dialer, err)
	}
}
