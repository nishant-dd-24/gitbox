//go:build !windows

package cli

import (
	"strings"
	"testing"
)

func TestUpstreamProxyLine(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	secret := "http://user:hunter2@proxy.corp:8080"
	for _, c := range []struct {
		up    string
		env   map[string]string
		level string
		has   string
	}{
		{"http://proxy.corp:3128", map[string]string{"HTTPS_PROXY": secret}, "info", "http://proxy.corp:3128 (egress"},
		{"", map[string]string{"https_proxy": secret}, "warn", "sets https_proxy, which Gitbox ignores"},
		{"", nil, "info", "none (direct connections)"},
	} {
		level, text := upstreamProxyLine(c.up, env(c.env))
		if level != c.level || !strings.Contains(text, c.has) || strings.Contains(text, "hunter2") {
			t.Errorf("%q %v: %s %q", c.up, c.env, level, text)
		}
	}
}
