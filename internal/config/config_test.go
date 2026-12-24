package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func write(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	if mode == 0o666 {
		fsafetest.Allow(t, p, fsafe.Read|fsafe.Write) // Windows ignores the mode
	}
	return p
}

func TestDefaultsMatchSRS(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Limits.MemoryMiB != 2048 || c.Limits.CPUs != 2 || c.Limits.Pids != 256 || c.Limits.TmpfsMiB != 512 {
		t.Fatalf("defaults differ from SRS §6.7: %+v", c.Limits)
	}
	if c.Backend != "bwrap" || c.Profile != "strict" {
		t.Fatalf("default backend/profile = %s/%s", c.Backend, c.Profile)
	}
	if len(c.Network.Allow) != 0 {
		t.Fatal("default egress allowlist must be empty")
	}
}

func TestLoadMissing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nope.json")
	if _, err := Load(p, false); err != nil {
		t.Fatalf("missing default config should yield defaults: %v", err)
	}
	if _, err := Load(p, true); err == nil {
		t.Fatal("missing explicit config should fail")
	}
}

func TestLoadValid(t *testing.T) {
	p := write(t, `{"profile":"standard","limits":{"memory_mib":4096,"cpus":1.5,"pids":512,"tmpfs_mib":256,"open_files":2048},
	"network":{"allow":["registry.npmjs.org","*.pythonhosted.org:443","proxy.golang.org:443"]},
	"toolchain":{"extra_ro_paths":["/opt/go"]}}`, 0o600)
	c, err := Load(p, true)
	if err != nil {
		t.Fatal(err)
	}
	if c.Profile != "standard" || c.Limits.MemoryMiB != 4096 || c.Backend != "bwrap" {
		t.Fatalf("unexpected config %+v", c)
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]string{
		"credential key":     `{"auth":{"client_id":"abc","token":"x"}}`,
		"nested credential":  `{"network":{"allow":[{"password":"x"}]}}`,
		"unknown key":        `{"backnd":"bwrap"}`,
		"bad backend":        `{"backend":"lxc"}`,
		"bad profile":        `{"profile":"loose"}`,
		"low memory":         `{"limits":{"memory_mib":1,"cpus":2,"pids":256,"tmpfs_mib":512,"open_files":1024}}`,
		"negative timeout":   `{"limits":{"memory_mib":2048,"cpus":2,"pids":256,"tmpfs_mib":512,"open_files":1024,"timeout_minutes":-1}}`,
		"endless timeout":    `{"limits":{"memory_mib":2048,"cpus":2,"pids":256,"tmpfs_mib":512,"open_files":1024,"timeout_minutes":153722868}}`,
		"endless idle":       `{"limits":{"memory_mib":2048,"cpus":2,"pids":256,"tmpfs_mib":512,"open_files":1024,"idle_timeout_minutes":153722868}}`,
		"ip allow":           `{"network":{"allow":["10.0.0.1"]}}`,
		"mid wildcard":       `{"network":{"allow":["a.*.com"]}}`,
		"single label":       `{"network":{"allow":["localhost"]}}`,
		"bad port":           `{"network":{"allow":["a.com:99999"]}}`,
		"proxy creds":        `{"network":{"upstream_proxy":"http://u:p@proxy:3128"}}`,
		"ro home":            `{"toolchain":{"extra_ro_paths":["/home/me/sdk"]}}`,
		"ro etc":             `{"toolchain":{"extra_ro_paths":["/etc"]}}`,
		"ro relative":        `{"toolchain":{"extra_ro_paths":["opt/go"]}}`,
		"ro unclean":         `{"toolchain":{"extra_ro_paths":["/opt/../etc"]}}`,
		"unpinned image":     `{"container":{"image":"debian:stable"}}`,
		"relative workspace": `{"workspace_root":"gitbox"}`,
		"trailing data":      `{} {}`,
		"bad client id":      `{"auth":{"client_id":"a b"}}`,
		"bad app":            `{"auth":{"app":"https://github.com/apps/x"}}`,
		"empty editor":       `{"editor":[]}`,
		"blank editor":       `{"editor":[""]}`,
		"editor escape":      `{"editor":["nvim","\u001b[2J"]}`,
		"editor as text":     `{"editor":"nvim"}`,
		"bad sign_in":        `{"trusted":{"sign_in":"never"}}`,
		"sign_in as bool":    `{"trusted":{"sign_in":true}}`,
		"trusted unknown":    `{"trusted":{"sign_inn":"session"}}`,
	}
	for name, body := range cases {
		p := write(t, body, 0o600)
		if _, err := Load(p, true); err == nil {
			t.Errorf("%s: Load succeeded, want error", name)
		}
	}
}

func TestLongestTimeout(t *testing.T) {
	p := write(t, `{"limits":{"memory_mib":2048,"cpus":2,"pids":256,"tmpfs_mib":512,"open_files":1024,"timeout_minutes":525600,"idle_timeout_minutes":525600}}`, 0o600)
	if _, err := Load(p, true); err != nil {
		t.Fatalf("a year: %v", err)
	}
}

func TestCredentialKeyMessage(t *testing.T) {
	p := write(t, `{"auth":{"access_token":"x"}}`, 0o600)
	_, err := Load(p, true)
	if err == nil || !strings.Contains(err.Error(), "never stores credentials") {
		t.Fatalf("want credential refusal, got %v", err)
	}
}

func TestLoadRejectsWritableByOthers(t *testing.T) {
	p := write(t, `{}`, 0o666)
	if _, err := Load(p, true); err == nil || !strings.Contains(err.Error(), "writable") {
		t.Fatalf("want writable refusal, got %v", err)
	}
}

func TestParseAllow(t *testing.T) {
	h, p, err := ParseAllow("Registry.NPMJS.org")
	if err != nil || h != "registry.npmjs.org" || p != 443 {
		t.Fatalf("got %q %d %v", h, p, err)
	}
	h, p, err = ParseAllow("*.example.com:8443")
	if err != nil || h != "*.example.com" || p != 8443 {
		t.Fatalf("got %q %d %v", h, p, err)
	}
}

func TestTrustedSignIn(t *testing.T) {
	if got := Default().TrustedSignInPolicy(); got != "session" {
		t.Fatalf("default policy %q, want session", got)
	}
	for _, v := range []string{"session", "every-operation"} {
		c, err := Load(write(t, `{"trusted":{"sign_in":"`+v+`"}}`, 0o600), true)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if got := c.TrustedSignInPolicy(); got != v {
			t.Fatalf("policy %q, want %q", got, v)
		}
	}
}
