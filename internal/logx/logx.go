// Package logx is Gitbox's only logger. Every line passes through Redact
// before it is written, so a secret that reaches the logger by mistake is
// masked (SRS §11). Logs go to stderr by default; a file sink exists only when
// the user asks for one.
package logx

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"sync"
	"time"
)

// Level controls verbosity.
type Level int

const (
	LevelError Level = iota
	LevelInfo
	LevelDebug
)

// Logger writes redacted, timestamped lines.
type Logger struct {
	mu    sync.Mutex
	out   io.Writer
	level Level
	sid   string
}

// New returns a logger writing to out at the given level.
func New(out io.Writer, level Level) *Logger {
	return &Logger{out: out, level: level}
}

// Default returns a stderr logger at LevelInfo.
func Default() *Logger { return New(os.Stderr, LevelInfo) }

// WithSession returns a copy that prefixes lines with a session ID.
func (l *Logger) WithSession(id string) *Logger {
	return &Logger{out: l.out, level: l.level, sid: id}
}

// SetLevel changes the level.
func (l *Logger) SetLevel(lv Level) {
	l.mu.Lock()
	l.level = lv
	l.mu.Unlock()
}

func (l *Logger) logf(lv Level, tag, format string, args ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if lv > l.level {
		return
	}
	msg := Redact(fmt.Sprintf(format, args...))
	prefix := time.Now().UTC().Format("15:04:05")
	if l.sid != "" {
		prefix += " [" + l.sid + "]"
	}
	fmt.Fprintf(l.out, "%s %s %s\n", prefix, tag, msg)
}

// Errorf logs at error level.
func (l *Logger) Errorf(format string, args ...any) { l.logf(LevelError, "ERROR", format, args...) }

// Infof logs at info level.
func (l *Logger) Infof(format string, args ...any) { l.logf(LevelInfo, "INFO ", format, args...) }

// Debugf logs at debug level.
func (l *Logger) Debugf(format string, args ...any) { l.logf(LevelDebug, "DEBUG", format, args...) }

var redactions = []struct {
	re   *regexp.Regexp
	repl string
}{
	// GitHub token formats: ghp_, gho_, ghu_, ghs_, ghr_ and fine-grained PATs.
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{16,}`), "[REDACTED-TOKEN]"},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`), "[REDACTED-TOKEN]"},
	// Authorization headers of any scheme.
	{regexp.MustCompile(`(?i)(authorization\s*[:=]\s*)(\S+\s+)?\S+`), "${1}[REDACTED]"},
	// Userinfo in URLs: scheme://user:pass@host
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s:@]+(:[^/\s@]*)?@`), "${1}[REDACTED]@"},
	// OAuth fields that may appear in form bodies or JSON.
	{regexp.MustCompile(`(?i)("?(access_token|refresh_token|device_code|client_secret|password|otp)"?\s*[:=]\s*"?)[^"&\s,}]+`), "${1}[REDACTED]"},
}

// Redact masks credentials in s. It is deliberately over-eager.
func Redact(s string) string {
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}
