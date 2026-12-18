//go:build windows

package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rodrigocfd/windigo/win"
	"github.com/sagernet/sing-box/common/networkquality"

	"github.com/cyannuk/sing-box-win/core"
)

// speedProgressEvery limits how often test progress reaches the tray tooltip.
const speedProgressEvery = time.Second

// speedMenu appends the «Проверка скорости» submenu of the running profile:
// latency of every node, and the speed of one. It returns the nodes in
// command order. While a check runs, only «Остановить» is available.
func (a *App) speedMenu(menu win.HMENU) []core.SpeedTarget {
	const label = "Проверка скорости"
	if a.state != core.StateRunning {
		appendMenu(menu, mfString|mfGrayed, 0, label)
		return nil
	}
	targets, err := a.runner.SpeedTargets()
	submenu, _ := win.CreatePopupMenu() // owned by menu
	if a.speedCancel != nil {
		appendMenu(submenu, mfString, cmdSpeedStop, "Остановить: "+a.speedJob)
		appendMenu(submenu, mfSeparator, 0, "")
	}
	running := a.speedCancel != nil
	switch {
	case err != nil:
		appendMenu(submenu, mfString|mfGrayed, 0, "(ядро не запущено)")
	case len(targets) == 0:
		appendMenu(submenu, mfString|mfGrayed, 0, "(нет узлов)")
	default:
		appendMenu(submenu, mfString|flagIf(running, mfGrayed), cmdLatencyAll, "Задержка всех узлов")
		appendMenu(submenu, mfSeparator, 0, "")
		for i, target := range targets {
			appendMenu(submenu, mfString|flagIf(running, mfGrayed), uintptr(cmdSpeedBase+i),
				"Скорость: "+target.Tag+" ("+target.Type+")")
		}
	}
	appendMenu(menu, mfPopup, uintptr(submenu), label)
	return targets
}

// beginSpeed registers a running check; the returned generation tells its
// result from that of a check stopped meanwhile.
func (a *App) beginSpeed(job string) (context.Context, uint64) {
	ctx, cancel := context.WithCancel(context.Background())
	a.speedGeneration++
	a.speedCancel, a.speedJob, a.speedStatus = cancel, job, job+"…"
	a.updateTray()
	return ctx, a.speedGeneration
}

// endSpeed reports whether the result of generation is still wanted.
func (a *App) endSpeed(generation uint64) bool {
	if generation != a.speedGeneration || a.speedCancel == nil {
		return false
	}
	a.speedCancel()
	a.speedCancel, a.speedJob, a.speedStatus = nil, "", ""
	a.updateTray()
	return true
}

// stopSpeed cancels the running check (menu, profile stopped or restarted).
func (a *App) stopSpeed() {
	if a.speedCancel == nil {
		return
	}
	a.logs.Append("[app] speed: " + a.speedJob + " stopped")
	a.speedGeneration++
	a.speedCancel()
	a.speedCancel, a.speedJob, a.speedStatus = nil, "", ""
	a.updateTray()
}

type latencyResult struct {
	target core.SpeedTarget
	delay  time.Duration
	err    error
}

// latencyAll measures the latency of every node concurrently.
func (a *App) latencyAll(targets []core.SpeedTarget) {
	if a.speedCancel != nil || len(targets) == 0 {
		return
	}
	ctx, generation := a.beginSpeed("задержка всех узлов")
	go func() {
		results := make([]latencyResult, len(targets))
		var wg sync.WaitGroup
		for i, target := range targets {
			wg.Add(1)
			go func() {
				defer wg.Done()
				delay, err := a.runner.Latency(ctx, target.Tag)
				results[i] = latencyResult{target, delay, err}
			}()
		}
		wg.Wait()
		a.post(func() {
			if a.endSpeed(generation) {
				a.onLatency(results)
			}
		})
	}()
}

func (a *App) onLatency(results []latencyResult) {
	// Fastest first, unreachable last.
	sort.SliceStable(results, func(i, j int) bool {
		if (results[i].err == nil) != (results[j].err == nil) {
			return results[i].err == nil
		}
		return results[i].delay < results[j].delay
	})
	lines := make([]string, 0, len(results))
	for _, result := range results {
		if result.err != nil {
			a.logs.Append(fmt.Sprintf("[app] latency: %s is unreachable via %s: %v", result.target.Tag, core.ProbeURL, result.err))
			lines = append(lines, result.target.Tag+" — недоступен")
			continue
		}
		ms := result.delay.Milliseconds()
		a.logs.Append(fmt.Sprintf("[app] latency: %s %d ms", result.target.Tag, ms))
		lines = append(lines, fmt.Sprintf("%s — %d мс", result.target.Tag, ms))
	}
	a.tray.Notify("Задержка узлов «"+a.profile+"»", strings.Join(lines, "\n"), false)
}

// speedTest runs the network quality test through one node; progress goes
// to the tray tooltip, the result to a notification and the log.
func (a *App) speedTest(target core.SpeedTarget) {
	if a.speedCancel != nil {
		return
	}
	// settings.json is edited by hand: take the test server as it is now.
	configURL := a.store.LoadSettings().SpeedTestConfigURL
	a.settings.SpeedTestConfigURL = configURL
	server := configURL
	if server == "" {
		server = "Apple (default)"
	}
	ctx, generation := a.beginSpeed("скорость «" + target.Tag + "»")
	a.logs.Append(fmt.Sprintf("[app] speed: testing %s (%s) with %s, up to ~30 s", target.Tag, target.Type, server))
	go func() {
		var mu sync.Mutex // progress comes from the test's goroutines
		var last time.Time
		result, err := a.runner.SpeedTest(ctx, target.Tag, configURL, func(progress networkquality.Progress) {
			mu.Lock()
			if time.Since(last) < speedProgressEvery {
				mu.Unlock()
				return
			}
			last = time.Now()
			mu.Unlock()
			status := speedProgressText(target.Tag, progress)
			a.post(func() {
				if generation == a.speedGeneration && a.speedCancel != nil {
					a.speedStatus = status
					a.updateTray()
				}
			})
		})
		a.post(func() {
			if a.endSpeed(generation) {
				a.onSpeed(target, result, err)
			}
		})
	}()
}

func speedProgressText(tag string, progress networkquality.Progress) string {
	switch progress.Phase {
	case networkquality.PhaseIdle:
		return "«" + tag + "»: задержка…"
	default:
		return fmt.Sprintf("«%s»: ↓ %s ↑ %s", tag,
			core.FormatBitrate(progress.DownloadCapacity), core.FormatBitrate(progress.UploadCapacity))
	}
}

func (a *App) onSpeed(target core.SpeedTarget, result *networkquality.Result, err error) {
	const caption = "Проверка скорости"
	if err != nil {
		if errors.Is(err, context.Canceled) {
			err = errors.New("прервана")
		}
		a.logs.Append(fmt.Sprintf("[app] speed: %s failed: %v", target.Tag, err))
		a.tray.Notify(caption, "«"+target.Tag+"»: "+err.Error(), true)
		return
	}
	a.logs.Append(fmt.Sprintf("[app] speed: %s download %s (accuracy %s), upload %s (accuracy %s), idle latency %d ms, responsiveness %d / %d RPM",
		target.Tag,
		networkquality.FormatBitrate(result.DownloadCapacity), result.DownloadCapacityAccuracy,
		networkquality.FormatBitrate(result.UploadCapacity), result.UploadCapacityAccuracy,
		result.IdleLatencyMs, result.DownloadRPM, result.UploadRPM))
	text := fmt.Sprintf("↓ %s  ↑ %s\nЗадержка %d мс, отзывчивость %d / %d RPM",
		core.FormatBitrate(result.DownloadCapacity), core.FormatBitrate(result.UploadCapacity),
		result.IdleLatencyMs, result.DownloadRPM, result.UploadRPM)
	if result.DownloadCapacityAccuracy == networkquality.AccuracyLow || result.UploadCapacityAccuracy == networkquality.AccuracyLow {
		text += "\nТочность низкая: канал нестабилен или тест был коротким."
	}
	a.tray.Notify(caption+" «"+target.Tag+"»", text, false)
}
