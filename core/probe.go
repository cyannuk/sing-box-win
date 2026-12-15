package core

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

const (
	ProbeURL     = "https://www.gstatic.com/generate_204"
	ProbeTimeout = 10 * time.Second
)

// ErrNoProbeTarget means the profile has no outbound worth checking (only
// direct/block).
var ErrNoProbeTarget = errors.New("no proxy outbound to check")

// ProbeTarget picks the outbound whose reachability is checked: route.final
// unless it is direct/block, otherwise the first other outbound or endpoint.
func ProbeTarget(options option.Options) string {
	types := map[string]string{}
	var order []string
	for _, outbound := range options.Outbounds {
		types[outbound.Tag] = outbound.Type
		order = append(order, outbound.Tag)
	}
	for _, endpoint := range options.Endpoints {
		types[endpoint.Tag] = endpoint.Type
		order = append(order, endpoint.Tag)
	}
	checkable := func(tag string) bool {
		outboundType, ok := types[tag]
		return ok && outboundType != C.TypeDirect && outboundType != C.TypeBlock
	}
	if options.Route != nil && checkable(options.Route.Final) {
		return options.Route.Final
	}
	for _, tag := range order {
		if checkable(tag) {
			return tag
		}
	}
	return ""
}

// Probe requests ProbeURL through an outbound of the running profile and
// succeeds only on HTTP 204: a block page or a reset injected on the way
// fails the check. The outbound is preferred when the profile has it
// (any type), otherwise the automatic ProbeTarget; tag is the one used.
func (r *Runner) Probe(ctx context.Context, preferred string) (tag string, delay time.Duration, err error) {
	r.mu.Lock()
	instance, coreCtx, tag := r.instance, r.ctx, r.probeTag
	r.mu.Unlock()
	if instance == nil {
		return "", 0, errors.New("core is not running")
	}
	outbound, ok := instance.Outbound().Outbound(preferred)
	if preferred != "" && ok {
		tag = preferred
	} else {
		if tag == "" {
			return "", 0, ErrNoProbeTarget
		}
		if outbound, ok = instance.Outbound().Outbound(tag); !ok {
			return tag, 0, fmt.Errorf("outbound %q not found", tag)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	stop := context.AfterFunc(coreCtx, cancel) // the core stopped meanwhile
	defer stop()
	delay, err = probe(ctx, coreCtx, outbound, ProbeURL)
	return tag, delay, err
}

func probe(ctx, coreCtx context.Context, dialer N.Dialer, link string) (time.Duration, error) {
	target, err := url.Parse(link)
	if err != nil {
		return 0, err
	}
	port := target.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[target.Scheme]
	}
	start := time.Now()
	client := http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialer.DialContext(ctx, N.NetworkTCP, M.ParseSocksaddrHostPortStr(target.Hostname(), port))
			},
			TLSClientConfig:   &tls.Config{RootCAs: adapter.RootPoolFromContext(coreCtx)},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return 0, err
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return 0, fmt.Errorf("unexpected HTTP %d instead of 204", response.StatusCode)
	}
	return time.Since(start), nil
}
