// Package logx is Gitbox's only logger. Every line passes through Redact
// before it is written, so a secret that reaches the logger by mistake is
// masked (SRS §11). Logs go to stderr by default; a file sink exists only when
// the user asks for one.
package logx

import (
	"fmt"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"io"
	"os"
	"regexp"
	"sync"
	"syscall"
	"time"
)

// Level controls verbosity.
type Level int

const (
	LevelError Level = iota
	LevelInfo
	LevelDebug
)

// Logger writes redacted, timestamped lines to one or more sinks, each
// with its own level.
type Logger struct {
	mu    *sync.Mutex
	sinks []sink
	sid   string
}

type sink struct {
	out   io.Writer
	level Level
}

// New returns a logger writing to out at the given level.
func New(out io.Writer, level Level) *Logger {
	return &Logger{mu: &sync.Mutex{}, sinks: []sink{{out, level}}}
}

// Default returns a stderr logger at LevelInfo.
func Default() *Logger { return New(os.Stderr, LevelInfo) }

// WithSession returns a copy that prefixes lines with a session ID.
func (l *Logger) WithSession(id string) *Logger {
	l.mu.Lock()
	defer l.mu.Unlock()
	return &Logger{mu: l.mu, sinks: append([]sink(nil), l.sinks...), sid: id}
}

// SetLevel changes the level of the first sink.
func (l *Logger) SetLevel(lv Level) {
	l.mu.Lock()
	l.sinks[0].level = lv
	l.mu.Unlock()
}

// AddSink adds another destination with its own level (the --log-file
// sink). Loggers derived earlier with WithSession do not see it.
func (l *Logger) AddSink(out io.Writer, level Level) {
	l.mu.Lock()
	l.sinks = append(l.sinks, sink{out, level})
	l.mu.Unlock()
}

func (l *Logger) logf(lv Level, tag, format string, args ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var line string
	for _, s := range l.sinks {
		if lv > s.level {
			continue
		}
		if line == "" {
			// Messages carry text from the sandbox, engines and GitHub: show
			// controls instead of passing them to the terminal, and indent
			// continuation lines so none can pose as an entry (D-042).
			msg := Redact(textsafe.Text(fmt.Sprintf(format, args...), 0, "    "))
			prefix := time.Now().UTC().Format("15:04:05")
			if l.sid != "" {
				prefix += " [" + l.sid + "]"
			}
			line = fmt.Sprintf("%s %s %s\n", prefix, tag, msg)
		}
		io.WriteString(s.out, line)
	}
}

// OpenFile opens a log file chosen by the user (--log-file) for appending.
// It is created 0600; an existing file must be a regular file owned by
// the caller and not readable or writable by others, and symlinks are
// refused, so a log cannot be redirected into someone else's file.
func OpenFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600) // NONBLOCK: a FIFO without a reader fails instead of hanging
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	switch {
	case !fi.Mode().IsRegular():
		err = fmt.Errorf("%s is not a regular file", path)
	case !ok || int(st.Uid) != os.Getuid():
		err = fmt.Errorf("%s is not owned by you", path)
	case fi.Mode().Perm()&0o077 != 0:
		err = fmt.Errorf("%s has mode %o; logs must not be accessible to others (chmod 600)", path, fi.Mode().Perm())
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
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
