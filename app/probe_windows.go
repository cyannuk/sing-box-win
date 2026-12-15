//go:build windows

package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cyannuk/sing-box-win/core"
)

const (
	probeFirst    = 5 * time.Second // after the profile started
	probeInterval = time.Minute
)

type probeStatus int

const (
	probeUnknown probeStatus = iota // not checked yet, or nothing to check
	probeOK
	probeFailed
)

// probeResult is one connectivity check of the running profile.
type probeResult struct {
	generation uint64
	tag        string
	delay      time.Duration
	err        error
}

// startProbe begins periodic checks of the running profile; any previous
// loop is stopped. Results arrive on the UI thread through onProbe.
func (a *App) startProbe() {
	a.stopProbe()
	ctx, cancel := context.WithCancel(context.Background())
	a.probeCancel = cancel
	a.probeGeneration++
	generation := a.probeGeneration
	// settings.json is edited by hand: take check_outbound as it is now.
	a.settings.CheckOutbound = a.store.LoadSettings().CheckOutbound
	preferred := a.settings.CheckOutbound
	go func() {
		timer := time.NewTimer(probeFirst)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			tag, delay, err := a.runner.Probe(ctx, preferred)
			if ctx.Err() != nil {
				return
			}
			a.post(func() { a.onProbe(probeResult{generation, tag, delay, err}) })
			if errors.Is(err, core.ErrNoProbeTarget) {
				return
			}
			timer.Reset(probeInterval)
		}
	}()
}

func (a *App) stopProbe() {
	if a.probeCancel != nil {
		a.probeCancel()
		a.probeCancel = nil
	}
	a.probeStatus, a.probeError, a.probeTag, a.probeWarned = probeUnknown, nil, "", false
}

func (a *App) onProbe(result probeResult) {
	if result.generation != a.probeGeneration || a.state != core.StateRunning {
		return // a result of a stopped or restarted profile
	}
	if errors.Is(result.err, core.ErrNoProbeTarget) {
		a.logs.Append("[app] check: the profile has only direct/block outbounds, nothing to check (set check_outbound in settings.json)")
		return
	}
	if preferred := a.settings.CheckOutbound; preferred != "" && result.tag != preferred && !a.probeWarned {
		a.probeWarned = true
		a.logs.Append(fmt.Sprintf("[app] check: check_outbound %q is not in profile %q, checking %q instead", preferred, a.profile, result.tag))
	}
	previous := a.probeStatus
	a.probeTag = result.tag
	if result.err != nil {
		a.probeStatus, a.probeError = probeFailed, result.err
		if previous != probeFailed {
			a.logs.Append(fmt.Sprintf("[app] check: %q is unreachable via %s: %v", result.tag, core.ProbeURL, result.err))
		}
	} else {
		a.probeStatus, a.probeError = probeOK, nil
		if previous != probeOK {
			a.logs.Append(fmt.Sprintf("[app] check: %q is reachable (%d ms)", result.tag, result.delay.Milliseconds()))
		}
	}
	a.updateTray()
}
