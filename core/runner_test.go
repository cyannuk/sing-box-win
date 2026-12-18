package core

import (
	"sync"
	"testing"
)

func directOptions(t *testing.T) []byte {
	return []byte(`{"log": {"level": "error"}, "outbounds": [{"type": "direct", "tag": "d"}]}`)
}

// Two Starts at once: each must succeed in turn, ending with one running core.
func TestConcurrentStart(t *testing.T) {
	runner := NewRunner(NewLogBuffer(16))
	defer runner.Stop()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, name := range []string{"a", "b"} {
		options, err := Parse(directOptions(t))
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = runner.Start(name, options)
		}()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("starts: %v", errs)
	}
	if state, _ := runner.State(); state != StateRunning {
		t.Fatalf("state %v", state)
	}
}

// A Stop while the core starts waits for the start and stops it.
func TestStopWhileStarting(t *testing.T) {
	runner := NewRunner(NewLogBuffer(16))
	stopped := make(chan struct{})
	var once sync.Once
	runner.OnState(func(state State, _ string, _ error) {
		if state == StateStarting {
			once.Do(func() {
				go func() {
					runner.Stop()
					close(stopped)
				}()
			})
		}
	})
	options, err := Parse(directOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start("a", options); err != nil {
		t.Fatal(err)
	}
	<-stopped
	runner.mu.Lock()
	instance := runner.instance
	runner.mu.Unlock()
	if state, _ := runner.State(); state != StateStopped || instance != nil {
		t.Fatalf("state %v, instance %v", state, instance)
	}
}
