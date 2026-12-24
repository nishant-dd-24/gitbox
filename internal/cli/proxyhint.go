//go:build !windows

package cli

// hostProxyVars are the proxy variables other programs read. Gitbox's
// host-side connections ignore them on purpose (D-033 c), which surprises
// people on networks that need a proxy (PLAN 8.4).
var hostProxyVars = []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "HTTP_PROXY", "http_proxy"}

// upstreamProxyLine is the --check line about the upstream proxy: its
// level ("info" or "warn") and text. It never prints a variable's value,
// which can hold a password.
func upstreamProxyLine(upstream string, getenv func(string) string) (level, text string) {
	if upstream != "" {
		return "info", upstream + " (egress, sign-in and Git go through it; --check does not contact it)"
	}
	for _, v := range hostProxyVars {
		if getenv(v) != "" {
			return "warn", "not set, but this shell sets " + v + ", which Gitbox ignores. " +
				"If this host reaches the internet only through a proxy, set network.upstream_proxy to http://host:port."
		}
	}
	return "info", "none (direct connections)"
}
