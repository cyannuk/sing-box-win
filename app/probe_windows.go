//go:build windows

package app

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/cyannuk/sing-box-win/core"
)

const (
	probeFirst    = 5 * time.Second // after the profile started
	probeInterval = time.Minute
)

// probeRound is one round of connectivity checks of the running profile.
type probeRound struct {
	generation uint64
	skipped    []string // check_* tags absent from the profile or not checkable
	results    map[string]error
	delays     map[string]time.Duration
	err        error // the core stopped
}

// startProbe begins periodic checks of the check_outbound tags of the
// running profile; any previous loop is stopped. Without such tags nothing
// is checked. Results arrive on the UI thread through onProbe.
func (a *App) startProbe() {
	a.stopProbe()
	a.probeGeneration++
	generation := a.probeGeneration
	// settings.json is edited by hand: take check_* as they are now.
	fresh := a.store.LoadSettings()
	a.settings.CheckOutbound, a.settings.CheckInbound = fresh.CheckOutbound, fresh.CheckInbound
	outbounds := append([]string(nil), fresh.CheckOutbound...)
	inbounds := append([]string(nil), fresh.CheckInbound...)
	if len(outbounds)+len(inbounds) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.probeCancel = cancel
	go func() {
		timer := time.NewTimer(probeFirst)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			round := a.probeAll(ctx, outbounds, inbounds)
			if ctx.Err() != nil {
				return
			}
			round.generation = generation
			a.post(func() { a.onProbe(round) })
			if round.err == nil && len(round.results) == 0 {
				return // none of the tags can be checked
			}
			timer.Reset(probeInterval)
		}
	}()
}

// probeAll checks the targets concurrently; results are keyed by the
// target's label ("vps", "inbound mixed-in").
func (a *App) probeAll(ctx context.Context, outbounds, inbounds []string) probeRound {
	targets, skipped, err := a.runner.ProbeTargets(outbounds, inbounds)
	round := probeRound{skipped: skipped, err: err, results: map[string]error{}, delays: map[string]time.Duration{}}
	if err != nil || len(targets) == 0 {
		return round
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			delay, err := a.runner.Probe(ctx, target)
			label := target.String()
			mu.Lock()
			round.results[label], round.delays[label] = err, delay
			mu.Unlock()
		}()
	}
	wg.Wait()
	return round
}

func (a *App) stopProbe() {
	if a.probeCancel != nil {
		a.probeCancel()
		a.probeCancel = nil
	}
	a.probeResults, a.probeWarned = nil, false
}

func (a *App) onProbe(round probeRound) {
	if round.generation != a.probeGeneration || a.state != core.StateRunning {
		return // a result of a stopped or restarted profile
	}
	if len(round.skipped) > 0 && !a.probeWarned {
		a.probeWarned = true
		for _, reason := range round.skipped {
			a.logs.Append(fmt.Sprintf("[app] check: %s (profile %q), skipped", reason, a.profile))
		}
	}
	if round.err != nil {
		return
	}
	previous := a.probeResults
	for _, tag := range sortedKeys(round.results) {
		err := round.results[tag]
		before, known := previous[tag]
		switch {
		case err != nil && (!known || before == nil):
			a.logs.Append(fmt.Sprintf("[app] check: %s is unreachable via %s: %v", tag, core.ProbeURL, err))
		case err == nil && (!known || before != nil):
			a.logs.Append(fmt.Sprintf("[app] check: %s is reachable (%d ms)", tag, round.delays[tag].Milliseconds()))
		}
	}
	a.probeResults = round.results
	a.updateTray()
}

// probeFailures returns the failed outbounds of the last round, sorted.
func (a *App) probeFailures() (tags []string, first error) {
	for _, tag := range sortedKeys(a.probeResults) {
		if err := a.probeResults[tag]; err != nil {
			tags = append(tags, tag)
			if first == nil {
				first = err
			}
		}
	}
	return tags, first
}

func sortedKeys(m map[string]error) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
