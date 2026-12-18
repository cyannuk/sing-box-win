package core

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/protocol/socks"
)

const (
	ProbeURL     = "https://www.gstatic.com/generate_204"
	ProbeTimeout = 10 * time.Second
)

// probeURL is what Probe requests: ProbeURL, a test hook.
var probeURL = ProbeURL

// ProbeTarget is an outbound (checked directly, routing rules do not apply)
// or an inbound (checked the way an application uses it, through routing).
type ProbeTarget struct {
	Inbound bool
	Tag     string
}

func (t ProbeTarget) String() string {
	if t.Inbound {
		return "inbound " + t.Tag
	}
	return t.Tag
}

// ProbeTargets resolves check_outbound and check_inbound tags against the
// running profile. skipped describes tags that are absent or whose inbound
// type cannot be checked.
func (r *Runner) ProbeTargets(outbounds, inbounds []string) (targets []ProbeTarget, skipped []string, err error) {
	r.mu.Lock()
	instance, options := r.instance, r.options
	r.mu.Unlock()
	if instance == nil {
		return nil, nil, errors.New("core is not running")
	}
	for _, tag := range outbounds {
		if _, ok := instance.Outbound().Outbound(tag); ok {
			targets = append(targets, ProbeTarget{Tag: tag})
		} else {
			skipped = append(skipped, fmt.Sprintf("outbound %q: not in the profile", tag))
		}
	}
	for _, tag := range inbounds {
		if _, err := inboundDialer(options, tag); err != nil {
			skipped = append(skipped, fmt.Sprintf("inbound %q: %v", tag, err))
		} else {
			targets = append(targets, ProbeTarget{Inbound: true, Tag: tag})
		}
	}
	return targets, skipped, nil
}

// inboundDialer returns how a local application reaches the network through
// the inbound: a SOCKS5 client for mixed, the system network for a tun that
// captures traffic with auto_route.
func inboundDialer(options option.Options, tag string) (N.Dialer, error) {
	for _, inbound := range options.Inbounds {
		if inbound.Tag != tag {
			continue
		}
		switch inboundOptions := inbound.Options.(type) {
		case *option.HTTPMixedInboundOptions:
			if inboundOptions.TLS != nil && inboundOptions.TLS.Enabled {
				return nil, errors.New("mixed with TLS is not supported")
			}
			address := netip.IPv4Unspecified()
			if inboundOptions.Listen != nil {
				address = inboundOptions.Listen.Build(address)
			}
			if address.IsUnspecified() {
				address = netip.AddrFrom4([4]byte{127, 0, 0, 1})
			}
			var username, password string
			if len(inboundOptions.Users) > 0 {
				username, password = inboundOptions.Users[0].Username, inboundOptions.Users[0].Password
			}
			server := M.SocksaddrFrom(address, inboundOptions.ListenPort)
			return socks.NewClient(N.SystemDialer, server, socks.Version5, username, password), nil
		case *option.TunInboundOptions:
			if !inboundOptions.AutoRoute {
				return nil, errors.New("tun without auto_route does not capture the application's traffic")
			}
			return N.SystemDialer, nil
		default:
			return nil, fmt.Errorf("%s inbound is not supported", inbound.Type)
		}
	}
	return nil, errors.New("not in the profile")
}

// Probe requests ProbeURL through the target and succeeds only on HTTP 204:
// a block page or a reset injected on the way fails the check.
func (r *Runner) Probe(ctx context.Context, target ProbeTarget) (time.Duration, error) {
	r.mu.Lock()
	instance, coreCtx, options := r.instance, r.ctx, r.options
	r.mu.Unlock()
	if instance == nil {
		return 0, errors.New("core is not running")
	}
	var dialer N.Dialer
	if target.Inbound {
		var err error
		if dialer, err = inboundDialer(options, target.Tag); err != nil {
			return 0, err
		}
	} else {
		outbound, ok := instance.Outbound().Outbound(target.Tag)
		if !ok {
			return 0, fmt.Errorf("outbound %q not found", target.Tag)
		}
		dialer = outbound
	}
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	stop := context.AfterFunc(coreCtx, cancel) // the core stopped meanwhile
	defer stop()
	return probe(ctx, coreCtx, dialer, probeURL)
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
