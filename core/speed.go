package core

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/sagernet/sing-box/common/networkquality"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

// LatencyAttempts is how many times Latency requests ProbeURL; the best
// time is reported, so the first request's DNS lookup and session setup do
// not count.
const LatencyAttempts = 3

// speedMaxRuntime is a test hook: networkquality's run time (0 — its default).
var speedMaxRuntime time.Duration

// SpeedTarget is an outbound or endpoint that can be measured.
type SpeedTarget struct {
	Tag      string
	Type     string
	Endpoint bool
}

// notMeasurable are outbound types that carry no traffic of their own.
var notMeasurable = map[string]bool{
	C.TypeBlock:    true,
	C.TypeDNS:      true,
	C.TypeSelector: true,
	C.TypeURLTest:  true,
}

// SpeedTargets lists the outbounds and then the endpoints of the running
// profile in profile order, without block/dns/selector/urltest.
func (r *Runner) SpeedTargets() ([]SpeedTarget, error) {
	r.mu.Lock()
	instance, options := r.instance, r.options
	r.mu.Unlock()
	if instance == nil {
		return nil, errors.New("core is not running")
	}
	return speedTargets(options), nil
}

func speedTargets(options option.Options) []SpeedTarget {
	var targets []SpeedTarget
	for _, outbound := range options.Outbounds {
		if !notMeasurable[outbound.Type] {
			targets = append(targets, SpeedTarget{Tag: outbound.Tag, Type: outbound.Type})
		}
	}
	for _, endpoint := range options.Endpoints {
		targets = append(targets, SpeedTarget{Tag: endpoint.Tag, Type: endpoint.Type, Endpoint: true})
	}
	return targets
}

// Latency is the best of LatencyAttempts requests of ProbeURL through the
// outbound or endpoint, routing rules aside; it stops at the first failure.
func (r *Runner) Latency(ctx context.Context, tag string) (time.Duration, error) {
	var best time.Duration
	for i := 0; i < LatencyAttempts; i++ {
		delay, err := r.Probe(ctx, ProbeTarget{Tag: tag})
		if err != nil {
			return 0, err
		}
		if best == 0 || delay < best {
			best = delay
		}
	}
	return best, nil
}

// SpeedTest runs the network quality test (download and upload capacity,
// idle latency, responsiveness under load) through the outbound or endpoint,
// routing rules aside. configURL is the networkquality configuration in
// Apple's format (version 1, download and upload URLs); empty selects Apple's
// servers. It must be http(s): the test fetches it through the node. It takes up to networkquality's default run time (about
// 20 s) plus the latency phase, and stops when ctx is done or the core stops.
// onProgress, when set, is called on the test's goroutines.
func (r *Runner) SpeedTest(ctx context.Context, tag, configURL string, onProgress func(networkquality.Progress)) (*networkquality.Result, error) {
	if configURL != "" {
		if parsed, err := url.Parse(configURL); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("speed_test_config_url %q: an http(s) URL is expected", configURL)
		}
	}
	r.mu.Lock()
	instance, coreCtx := r.instance, r.ctx
	r.mu.Unlock()
	if instance == nil {
		return nil, errors.New("core is not running")
	}
	// Endpoints are found here too: the outbound manager falls back to them.
	outbound, ok := instance.Outbound().Outbound(tag)
	if !ok {
		return nil, fmt.Errorf("outbound %q not found", tag)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(coreCtx, cancel) // the core stopped meanwhile
	defer stop()
	// The outbound gets the test servers' names, not addresses resolved here:
	// a proxy resolves them at its end, so the CDN picks a node near the exit.
	client := networkquality.NewHTTPClient(outbound)
	defer client.CloseIdleConnections()
	return networkquality.Run(networkquality.Options{
		ConfigURL:  configURL,
		MaxRuntime: speedMaxRuntime,
		HTTPClient: client,
		Context:    ctx,
		OnProgress: onProgress,
	})
}

// FormatBitrate formats bits per second for the UI: «87,3 Мбит/с».
func FormatBitrate(bps int64) string {
	var text string
	switch {
	case bps >= 1_000_000_000:
		text = fmt.Sprintf("%.2f Гбит/с", float64(bps)/1e9)
	case bps >= 1_000_000:
		text = fmt.Sprintf("%.1f Мбит/с", float64(bps)/1e6)
	case bps >= 1_000:
		text = fmt.Sprintf("%.0f Кбит/с", float64(bps)/1e3)
	default:
		text = fmt.Sprintf("%d бит/с", bps)
	}
	return decimalComma(text)
}

func decimalComma(text string) string {
	b := []byte(text)
	for i, c := range b {
		if c == '.' {
			b[i] = ','
			break
		}
	}
	return string(b)
}
