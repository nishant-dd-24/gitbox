package session

import (
	"context"
	"net"
	"net/netip"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/egress"
	"github.com/nishant-dd-24/gitbox/internal/logx"
)

// Egress wiring (DESIGN §8): the proxy listens on <rt>/egress.sock, which
// is bound at /run/gitbox/egress.sock; `__shim` serves it on
// 127.0.0.1:3128, where the proxy variables point.
const (
	egressSocket = "egress.sock"
	egressInside = "/run/gitbox/egress.sock"
	egressPort   = "127.0.0.1:3128"
)

var proxyEnv = map[string]string{
	"HTTPS_PROXY": "http://" + egressPort,
	"https_proxy": "http://" + egressPort,
	"HTTP_PROXY":  "http://" + egressPort,
	"http_proxy":  "http://" + egressPort,
	"ALL_PROXY":   "http://" + egressPort,
	"NO_PROXY":    "127.0.0.1,localhost",
	"no_proxy":    "127.0.0.1,localhost",
}

// startEgress starts the egress proxy on a unix socket at path. The
// allowlist and upstream proxy were validated with the configuration.
func startEgress(n config.Network, path string, resolve func(context.Context, string) ([]netip.Addr, error), log *logx.Logger, onFailure func(error)) (*egress.Proxy, error) {
	rules, err := egress.ParseRules(n.Allow)
	if err != nil {
		return nil, err
	}
	local, err := egress.LocalAddrs()
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	p := &egress.Proxy{
		Rules:     rules,
		Upstream:  strings.TrimPrefix(n.UpstreamProxy, "http://"),
		Local:     local,
		Log:       log,
		Resolve:   resolve,
		OnFailure: onFailure,
	}
	go func() {
		if err := p.Serve(l); err != nil {
			log.Errorf("egress proxy stopped: %v", err)
		}
	}()
	log.Infof("egress proxy: %d allowlist entries", len(rules))
	return p, nil
}
