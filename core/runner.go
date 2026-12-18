package core

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	box "github.com/sagernet/sing-box"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/json"
)

type State int

const (
	StateStopped State = iota
	StateStarting
	StateRunning
	StateStopping
)

func (s State) String() string {
	switch s {
	case StateStarting:
		return "starting"
	case StateRunning:
		return "running"
	case StateStopping:
		return "stopping"
	default:
		return "stopped"
	}
}

// Parse decodes a profile with the application's restricted registries.
func Parse(content []byte) (option.Options, error) {
	return json.UnmarshalExtendedContext[option.Options](Context(context.Background()), content)
}

// Check decodes the profile and builds (without starting) the core, which
// validates references between inbounds, outbounds, rules and DNS servers.
func Check(content []byte) error {
	options, err := Parse(content)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(Context(context.Background()))
	defer cancel()
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		return err
	}
	return instance.Close()
}

// NeedsElevation reports whether the profile creates a network interface,
// which on Windows takes administrator rights: a tun inbound (whatever its
// stack), or a wireguard endpoint with "system": true. A userspace wireguard
// endpoint (the default) runs on gVisor and needs none.
func NeedsElevation(options option.Options) bool {
	for _, inbound := range options.Inbounds {
		if inbound.Type == C.TypeTun {
			return true
		}
	}
	for _, endpoint := range options.Endpoints {
		if wg, ok := endpoint.Options.(*option.WireGuardEndpointOptions); ok && wg.System {
			return true
		}
	}
	return false
}

// Runner owns at most one running core instance.
type Runner struct {
	Logs *LogBuffer

	// op serializes Start and Stop: a Start racing another would leave the
	// state of the loser over the winner's running core, and a Stop arriving
	// while the core starts would find nothing to stop.
	op sync.Mutex
	// abandoned is set when a core did not close in time: it may still hold
	// the cache file, its ports and the TUN, so a new core would fail with
	// an obscure error. Guarded by op.
	abandoned bool

	mu       sync.Mutex
	state    State
	profile  string
	instance *box.Box
	ctx      context.Context // the running core's context
	options  option.Options  // the running profile
	cancel   context.CancelFunc
	onState  func(state State, profile string, err error)
}

func NewRunner(logs *LogBuffer) *Runner {
	return &Runner{Logs: logs}
}

// OnState sets the callback for state changes. It is called on a background
// goroutine; err is non-nil when a start failed.
func (r *Runner) OnState(fn func(state State, profile string, err error)) {
	r.mu.Lock()
	r.onState = fn
	r.mu.Unlock()
}

func (r *Runner) State() (State, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state, r.profile
}

func (r *Runner) setState(state State, profile string, err error) {
	r.mu.Lock()
	r.state = state
	r.profile = profile
	fn := r.onState
	r.mu.Unlock()
	if fn != nil {
		fn(state, profile, err)
	}
}

// Start stops the running instance (if any) and starts the given profile.
// It blocks until the core has started or failed.
func (r *Runner) Start(profile string, options option.Options) (err error) {
	r.op.Lock()
	defer r.op.Unlock()
	r.stop()
	r.setState(StateStarting, profile, nil)
	if r.abandoned {
		err = errors.New("the previous core did not stop in time and may still hold its ports, cache file and TUN: restart sing-box-win")
		r.Logs.Append("[app] start failed: " + err.Error())
		r.setState(StateStopped, profile, err)
		return err
	}
	ctx, cancel := context.WithCancel(Context(context.Background()))
	defer func() {
		if err != nil { // runs after the recover below has turned a panic into err
			cancel()
		}
	}()
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("core panic: %v\n%s", recovered, debug.Stack())
		}
		if err != nil {
			r.Logs.Append("[app] start failed: " + err.Error())
			r.setState(StateStopped, profile, err)
		}
	}()
	if options.Log != nil && options.Log.Level != "" {
		level, parseErr := log.ParseLevel(options.Log.Level)
		if parseErr == nil {
			r.Logs.SetLevel(level)
		}
	} else {
		r.Logs.SetLevel(log.LevelInfo)
	}
	instance, err := box.New(box.Options{Context: ctx, Options: options, PlatformLogWriter: r.Logs})
	if err != nil {
		return E.Cause(err, "create core")
	}
	err = instance.Start()
	if err != nil {
		return E.Cause(err, "start core")
	}
	r.mu.Lock()
	r.instance = instance
	r.ctx = ctx
	r.options = options
	r.cancel = cancel
	r.mu.Unlock()
	r.setState(StateRunning, profile, nil)
	return nil
}

// Stop closes the running instance; while a profile starts, it waits for the
// start and stops the result. A close that does not return within
// C.FatalStopTimeout is abandoned (the process keeps running).
func (r *Runner) Stop() {
	r.op.Lock()
	defer r.op.Unlock()
	r.stop()
}

func (r *Runner) stop() {
	r.mu.Lock()
	instance, cancel, profile := r.instance, r.cancel, r.profile
	r.instance, r.cancel, r.ctx, r.options = nil, nil, nil, option.Options{}
	r.mu.Unlock()
	if instance == nil {
		return
	}
	r.setState(StateStopping, profile, nil)
	cancel()
	done := make(chan error, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				done <- fmt.Errorf("core panic on close: %v", recovered)
			}
		}()
		done <- instance.Close()
	}()
	select {
	case err := <-done:
		if err != nil {
			r.Logs.Append("[app] close: " + err.Error())
		}
	case <-time.After(C.FatalStopTimeout):
		r.abandoned = true
		r.Logs.Append("[app] core did not close in time")
	}
	r.setState(StateStopped, profile, nil)
}
