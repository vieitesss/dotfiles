// Package shell provides POSIX shell word quoting.
package shell

import "strings"

// Quote formats s as a single POSIX shell word. Safe ASCII words are left bare;
// empty strings and strings containing any other character (including newlines)
// are wrapped in single quotes with embedded single quotes escaped.
func Quote(s string) string {
	if s == "" {
		return "''"
	}
	if isSafeWord(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isSafeWord(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '/' || c == '=' || c == ':' || c == '@' || c == '+' || c == ',' || c == '%' || c == '-') {
			return false
		}
	}
	return true
}
