package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box/common/networkquality"
)

func TestFormatBitrate(t *testing.T) {
	for bps, want := range map[int64]string{
		500:           "500 бит/с",
		64_000:        "64 Кбит/с",
		87_340_000:    "87,3 Мбит/с",
		1_250_000_000: "1,25 Гбит/с",
	} {
		if got := FormatBitrate(bps); got != want {
			t.Errorf("%d: %q, want %q", bps, got, want)
		}
	}
}

// networkQualityServer serves a networkquality configuration over plain
// HTTP: small and large downloads and an upload sink.
func networkQualityServer(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	var server *httptest.Server
	mux.HandleFunc("/config", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"version": 1, "urls": {"small_download_url": "%[1]s/small", "large_download_url": "%[1]s/large", "upload_url": "%[1]s/upload"}}`, server.URL)
	})
	mux.HandleFunc("/small", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x")) })
	mux.HandleFunc("/large", func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 64<<10)
		for r.Context().Err() == nil {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body) })
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestSpeed(t *testing.T) {
	runner := NewRunner(NewLogBuffer(16))
	if _, err := runner.SpeedTargets(); err == nil {
		t.Fatal("stopped core must fail")
	}
	options, err := Parse([]byte(`{
	  "log": {"level": "error"},
	  "outbounds": [
	    {"type": "direct", "tag": "d"},
	    {"type": "block", "tag": "b"},
	    {"type": "ssh", "tag": "s1", "server": "127.0.0.1", "server_port": 1, "password": "x"}
	  ],
	  "endpoints": [
	    {"type": "wireguard", "tag": "wg", "address": ["10.0.0.2/32"],
	     "private_key": "eCtXsJZ27+4PbhDkHnB923tkUn2Gj59wZw5wFA75MnU=",
	     "peers": [{"address": "127.0.0.1", "port": 1, "public_key": "Z1XXLsKYkYxuiYjJIkRvtIKFepCYHTgON+GwPq7SOV4=", "allowed_ips": ["0.0.0.0/0"]}]}
	  ],
	  "route": {"final": "d"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start("p", options); err != nil {
		t.Fatal(err)
	}
	defer runner.Stop()

	targets, err := runner.SpeedTargets()
	want := []SpeedTarget{{Tag: "d", Type: "direct"}, {Tag: "s1", Type: "ssh"}, {Tag: "wg", Type: "wireguard", Endpoint: true}}
	if err != nil || !reflect.DeepEqual(targets, want) {
		t.Fatalf("targets: %+v %v", targets, err)
	}

	server := networkQualityServer(t)
	speedMaxRuntime = 2 * time.Second
	defer func() { speedMaxRuntime = 0 }()
	var progress atomic.Int32 // called from the test's goroutines
	result, err := runner.SpeedTest(context.Background(), "d", server.URL+"/config", func(networkquality.Progress) { progress.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	if result.DownloadCapacity <= 0 || result.UploadCapacity <= 0 || progress.Load() == 0 {
		t.Fatalf("result %+v, %d progress calls", result, progress.Load())
	}

	// The endpoint is found (and fails to connect: there is no peer).
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := runner.SpeedTest(ctx, "wg", server.URL+"/config", nil); err == nil || strings.Contains(err.Error(), "not found") {
		t.Fatalf("endpoint: %v", err)
	}
	if _, err := runner.SpeedTest(context.Background(), "x", "", nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown tag: %v", err)
	}
	for _, bad := range []string{"ftp://nq.example/config", "nq.example/config", "https://"} {
		if _, err := runner.SpeedTest(context.Background(), "d", bad, nil); err == nil || !strings.Contains(err.Error(), "speed_test_config_url") {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := runner.Latency(context.Background(), "s1"); err == nil {
		t.Fatal("ssh to a closed port must fail")
	}
}
