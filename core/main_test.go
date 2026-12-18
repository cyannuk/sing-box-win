package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// TestMain runs the tests in a temporary directory: a started core opens
// its cache file (cache.db) in the working directory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "sing-box-win-core-")
	if err != nil {
		panic(err)
	}
	if err := os.Chdir(dir); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// Probe through a running core's outbound, and its cancellation by Stop.
func TestRunnerProbe(t *testing.T) {
	hang := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hang" {
			select {
			case <-hang:
			case <-r.Context().Done():
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	defer close(hang)

	runner := NewRunner(NewLogBuffer(16))
	options, err := Parse(directOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start("p", options); err != nil {
		t.Fatal(err)
	}
	probeURL = server.URL + "/generate_204"
	defer func() { probeURL = ProbeURL }()
	if _, err := runner.Probe(context.Background(), ProbeTarget{Tag: "d"}); err != nil {
		t.Fatalf("probe via the outbound: %v", err)
	}
	if delay, err := runner.Latency(context.Background(), "d"); err != nil || delay <= 0 {
		t.Fatalf("latency: %v %v", delay, err)
	}
	if _, err := runner.Probe(context.Background(), ProbeTarget{Tag: "absent"}); err == nil {
		t.Fatal("absent outbound must fail")
	}

	// A probe in flight ends when the core stops.
	probeURL = server.URL + "/hang"
	done := make(chan error, 1)
	go func() {
		_, err := runner.Probe(context.Background(), ProbeTarget{Tag: "d"})
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	runner.Stop()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("probe must fail when the core stops")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("probe not cancelled by Stop")
	}
	if _, err := runner.Probe(context.Background(), ProbeTarget{Tag: "d"}); err == nil {
		t.Fatal("stopped core must fail")
	}
}
