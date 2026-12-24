// Package config loads and validates Gitbox's persistent configuration
// (SRS §9.3). Configuration never holds credentials: unknown keys are
// rejected and credential-looking keys get a specific error.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// Limits are resource limits for one session (SRS §6.7).
type Limits struct {
	MemoryMiB          int     `json:"memory_mib"`
	CPUs               float64 `json:"cpus"`
	Pids               int     `json:"pids"`
	TmpfsMiB           int     `json:"tmpfs_mib"`
	OpenFiles          int     `json:"open_files"`
	TimeoutMinutes     int     `json:"timeout_minutes"`
	IdleTimeoutMinutes int     `json:"idle_timeout_minutes"`
}

// Network is the egress policy (SRS §6.4).
type Network struct {
	// Allow lists "host", "host:port" or "*.suffix[:port]"; port defaults to 443.
	Allow []string `json:"allow"`
	// UpstreamProxy is an optional http://host:port proxy the host side must use.
	UpstreamProxy string `json:"upstream_proxy"`
}

// Auth configures GitHub device authorization.
type Auth struct {
	ClientID string   `json:"client_id"`
	Scopes   []string `json:"scopes"`
	// App is the GitHub App's short name, as in github.com/apps/NAME. With it
	// Gitbox can say where a project's owner allows it.
	App string `json:"app,omitempty"`
	// IdleSignOut is after how long without a key or the mouse, in
	// whatever program, Managed Mode signs out of GitHub; "" is
	// DefaultIdleSignOut (D-086 s).
	IdleSignOut string `json:"idle_sign_out,omitempty"`
}

// The bounds of auth.idle_sign_out. It cannot be turned off: a shared PC
// must not keep a sign-in that its owner forgot.
const (
	MinIdleSignOut     = time.Minute
	MaxIdleSignOut     = time.Hour
	DefaultIdleSignOut = 15 * time.Minute
)

// Idle is the time of auth.idle_sign_out in force. The value has passed
// Validate, so it parses.
func (a Auth) Idle() time.Duration {
	if d, err := time.ParseDuration(a.IdleSignOut); err == nil {
		return d
	}
	return DefaultIdleSignOut
}

// Toolchain lists extra read-only host paths to expose (e.g. /opt/go).
type Toolchain struct {
	ExtraROPaths []string `json:"extra_ro_paths"`
}

// Container configures the Docker/Podman backends.
type Container struct {
	Image string `json:"image"` // must be pinned by digest
}

// Config is the whole configuration file.
type Config struct {
	Backend       string    `json:"backend"`
	Profile       string    `json:"profile"`
	WorkspaceRoot string    `json:"workspace_root"`
	Limits        Limits    `json:"limits"`
	Network       Network   `json:"network"`
	Auth          Auth      `json:"auth"`
	Toolchain     Toolchain `json:"toolchain"`
	Container     Container `json:"container"`
	// UI, Git and Recovery are the addendum's sections (D-025, D-060).
	// The experience level is presentation only (D-024).
	UI       UI       `json:"ui"`
	Git      Git      `json:"git"`
	Recovery Recovery `json:"recovery"`
	// Editor is the terminal editor `gitbox edit` runs in the sandbox,
	// as words, never through a shell; empty is the first one found
	// (D-070).
	Editor []string `json:"editor"`
	// Trusted configures Trusted Mode (D-071, D-079).
	Trusted Trusted `json:"trusted"`
}

// Trusted configures Trusted Mode.
type Trusted struct {
	// SignIn is "session" (one sign-in kept until the session ends,
	// D-078) or "every-operation" (a sign-in for each fetch and upload,
	// D-079). Empty is "session".
	SignIn string `json:"sign_in"`
}

// TrustedSignInPolicy returns the configured sign-in policy, with the
// default filled in.
func (c *Config) TrustedSignInPolicy() string {
	if c.Trusted.SignIn == "" {
		return "session"
	}
	return c.Trusted.SignIn
}

// Default returns the built-in defaults.
func Default() *Config {
	return &Config{
		Backend:       "bwrap",
		Profile:       "strict",
		WorkspaceRoot: "~/gitbox/workspaces",
		Limits: Limits{
			MemoryMiB: 2048,
			CPUs:      2,
			Pids:      256,
			TmpfsMiB:  512,
			OpenFiles: 1024,
		},
		Auth:     Auth{Scopes: []string{"repo"}},
		UI:       defaultUI(),
		Recovery: defaultRecovery(),
	}
}

// DefaultPath returns $XDG_CONFIG_HOME/gitbox/config.json or
// ~/.config/...; on Windows %AppData%\Gitbox\config.json.
func DefaultPath() (string, error) {
	if runtime.GOOS == "windows" {
		d, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(d, "Gitbox", "config.json"), nil
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" && filepath.IsAbs(x) {
		return filepath.Join(x, "gitbox", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "gitbox", "config.json"), nil
}

var credentialKey = regexp.MustCompile(`(?i)token|secret|passw|credential|private_?key|otp`)

// Load reads path. A missing file at the default path yields defaults; a
// missing explicitly requested file is an error.
//
// On a PC where an administrator has installed Gitbox for everybody, the
// file beside the program comes first (machineFile), and path only says
// what is to be different.
func Load(path string, explicit bool) (*Config, error) {
	cfg, err := base()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return cfg, cfg.Validate()
	}
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := checkFileSafety(path); err != nil {
		return nil, err
	}
	return decode(cfg, data, path)
}

// base is what holds where the user's own file says nothing.
func base() (*Config, error) {
	name := machineFile()
	if name == "" {
		return Default(), nil
	}
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return parse(data, name)
}

// parse decodes a configuration file's contents over the defaults.
func parse(data []byte, path string) (*Config, error) { return decode(Default(), data, path) }

func decode(cfg *Config, data []byte, path string) (*Config, error) {
	if err := rejectCredentialKeys(data); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("config %s: trailing data after JSON object", path)
	}
	return cfg, cfg.Validate()
}

// checkFileSafety refuses a config another user could have written: it
// controls the egress allowlist and mounted paths.
func checkFileSafety(path string) error {
	fi, err := fsafe.Stat(path)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if !fi.Mine {
		return fmt.Errorf("config: %s is owned by %s, not you (%s)", path, fi.Owner, fsafe.Me())
	}
	if fi.Others&fsafe.Write != 0 {
		return fmt.Errorf("config: %s is group- or world-writable (%s)%s", path, fi.Note(), fsafe.Hint("; run chmod go-w"))
	}
	return nil
}

func rejectCredentialKeys(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	var walk func(any, string) error
	walk = func(v any, at string) error {
		switch t := v.(type) {
		case map[string]any:
			for k, val := range t {
				if credentialKey.MatchString(k) {
					return fmt.Errorf("config: key %q at %s looks like a credential; Gitbox never stores credentials in configuration", k, at)
				}
				if err := walk(val, at+"."+k); err != nil {
					return err
				}
			}
		case []any:
			for i, val := range t {
				if err := walk(val, fmt.Sprintf("%s[%d]", at, i)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(v, "$")
}

// Validate checks every field.
func (c *Config) Validate() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if c.Editor != nil {
		if len(c.Editor) == 0 || c.Editor[0] == "" || len(c.Editor) > 32 {
			add("editor: want the editor's words, such as [\"nvim\"], or no editor key")
		}
		for _, w := range c.Editor {
			if strings.ContainsFunc(w, func(r rune) bool { return r < 0x20 || r == 0x7f }) || len(w) > 4096 {
				add("editor: %q has a control character or is too long", w)
				break
			}
		}
	}
	switch c.Trusted.SignIn {
	case "", "session", "every-operation":
	default:
		add("trusted.sign_in %q: want \"session\" or \"every-operation\"", c.Trusted.SignIn)
	}
	switch c.Backend {
	case "bwrap", "docker", "podman", "auto":
	default:
		add("backend %q: want bwrap, docker, podman or auto", c.Backend)
	}
	switch c.Profile {
	case "strict", "standard":
	default:
		add("profile %q: want strict or standard", c.Profile)
	}
	if c.WorkspaceRoot == "" {
		add("workspace_root is empty")
	} else if !strings.HasPrefix(c.WorkspaceRoot, "~/") && !filepath.IsAbs(c.WorkspaceRoot) {
		add("workspace_root %q must be absolute or start with ~/", c.WorkspaceRoot)
	}
	l := c.Limits
	if l.MemoryMiB < 64 || l.MemoryMiB > 1<<20 {
		add("limits.memory_mib %d out of range 64..1048576", l.MemoryMiB)
	}
	if l.CPUs <= 0 || l.CPUs > 1024 {
		add("limits.cpus %v out of range (0, 1024]", l.CPUs)
	}
	if l.Pids < 16 || l.Pids > 1<<22 {
		add("limits.pids %d out of range 16..4194304", l.Pids)
	}
	if l.TmpfsMiB < 1 || l.TmpfsMiB > 1<<20 {
		add("limits.tmpfs_mib %d out of range 1..1048576", l.TmpfsMiB)
	}
	if l.OpenFiles < 64 || l.OpenFiles > 1<<20 {
		add("limits.open_files %d out of range 64..1048576", l.OpenFiles)
	}
	if l.TimeoutMinutes < 0 || l.TimeoutMinutes > maxTimeoutMinutes {
		add("limits.timeout_minutes %d out of range 0..%d (0: no limit)", l.TimeoutMinutes, maxTimeoutMinutes)
	}
	if l.IdleTimeoutMinutes < 0 || l.IdleTimeoutMinutes > maxTimeoutMinutes {
		add("limits.idle_timeout_minutes %d out of range 0..%d (0: no limit)", l.IdleTimeoutMinutes, maxTimeoutMinutes)
	}
	for _, a := range c.Network.Allow {
		if _, _, err := ParseAllow(a); err != nil {
			add("network.allow %q: %v", a, err)
		}
	}
	if p := c.Network.UpstreamProxy; p != "" {
		if err := validateUpstream(p); err != nil {
			add("network.upstream_proxy: %v", err)
		}
	}
	if s := c.Auth.IdleSignOut; s != "" {
		d, err := time.ParseDuration(s)
		switch {
		case !managed:
			add("auth.idle_sign_out is for Managed Mode, which is on Windows only")
		case err != nil:
			add("auth.idle_sign_out %q: want a duration such as 15m", s)
		case d < MinIdleSignOut || d > MaxIdleSignOut:
			add("auth.idle_sign_out %q out of range %v..%v", s, MinIdleSignOut, MaxIdleSignOut)
		}
	}
	if id := c.Auth.ClientID; id != "" && !regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`).MatchString(id) {
		add("auth.client_id %q has unexpected characters", id)
	}
	if a := c.Auth.App; a != "" && !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,98}$`).MatchString(a) {
		add("auth.app %q is no short name of a GitHub App, as in github.com/apps/NAME", a)
	}
	for _, s := range c.Auth.Scopes {
		if !regexp.MustCompile(`^[a-z:_]{1,40}$`).MatchString(s) {
			add("auth.scopes entry %q is not a valid scope name", s)
		}
	}
	for _, p := range c.Toolchain.ExtraROPaths {
		if err := validateROPath(p); err != nil {
			add("toolchain.extra_ro_paths %q: %v", p, err)
		}
	}
	if img := c.Container.Image; img != "" && !strings.Contains(img, "@sha256:") {
		add("container.image %q must be pinned by digest (name@sha256:...)", img)
	}
	c.validateExperience(add)
	if len(errs) > 0 {
		return fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return nil
}

// maxTimeoutMinutes is a year. A number too large for a duration would
// otherwise wrap around and end a session at once, or never.
const maxTimeoutMinutes = 366 * 24 * 60

var hostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// ParseAllow parses an egress allowlist entry. It returns the host pattern
// (lowercase, possibly "*.suffix") and port.
func ParseAllow(s string) (string, int, error) {
	host, port := s, 443
	if h, p, err := net.SplitHostPort(s); err == nil {
		n, perr := strconv.Atoi(p)
		if perr != nil || n < 1 || n > 65535 {
			return "", 0, fmt.Errorf("bad port %q", p)
		}
		host, port = h, n
	}
	host = strings.ToLower(host)
	if net.ParseIP(strings.Trim(host, "[]")) != nil {
		return "", 0, errors.New("IP literals are not allowed; use a hostname")
	}
	name := strings.TrimPrefix(host, "*.")
	if strings.Contains(name, "*") {
		return "", 0, errors.New("only a leading *. wildcard is allowed")
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return "", 0, errors.New("hostname needs at least two labels")
	}
	for _, lb := range labels {
		if !hostLabel.MatchString(lb) {
			return "", 0, fmt.Errorf("invalid hostname label %q", lb)
		}
	}
	return host, port, nil
}

func validateUpstream(p string) error {
	if !strings.HasPrefix(p, "http://") {
		return errors.New("must be http://host:port")
	}
	hp := strings.TrimPrefix(p, "http://")
	if strings.ContainsAny(hp, "@/") {
		return errors.New("must not contain credentials or a path")
	}
	if _, _, err := net.SplitHostPort(hp); err != nil {
		return err
	}
	return nil
}

// forbiddenRO are host trees that must never be exposed, even read-only.
var forbiddenRO = []string{"/", "/etc", "/home", "/root", "/run", "/var", "/proc", "/sys", "/dev", "/tmp", "/boot", "/mnt", "/media", "/srv"}

func validateROPath(p string) error {
	// These are paths for a Linux sandbox, whatever system reads the file.
	if !path.IsAbs(p) || path.Clean(p) != p {
		return errors.New("must be an absolute, clean path")
	}
	for _, f := range forbiddenRO {
		if p == f || (f != "/" && strings.HasPrefix(p, f+"/")) {
			return fmt.Errorf("paths under %s are not allowed", f)
		}
	}
	if p == "/usr" || strings.HasPrefix(p, "/usr/") {
		return errors.New("/usr is already mounted")
	}
	return nil
}
