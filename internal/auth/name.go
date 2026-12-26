package auth

import (
	"regexp"
	"strings"
)

var notInName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// ProjectName makes a name out of s that GitHub takes for a project as it is,
// or "" if nothing of s can be in one.
func ProjectName(s string) string {
	s = notInName.ReplaceAllString(s, "-")
	for {
		was := s
		if n := len(s) - len(".git"); n >= 0 && strings.EqualFold(s[n:], ".git") {
			s = s[:n]
		}
		s = strings.Trim(s[:min(len(s), 50)], "-.")
		if s == was {
			return s
		}
	}
}
