// Package mailredact hides what a mail sender's error must not repeat.
package mailredact

import (
	"sort"
	"strings"

	"github.com/angvp/tango/mail"
)

// Text removes from text, whatever its case, the message's recipient, its
// body (whole and line by line) and every secret, so a Sender's error that
// echoes them can be logged or stored.
func Text(text string, message mail.Message, secrets ...string) string {
	hidden := append([]string{message.To, message.Text}, secrets...)
	hidden = append(hidden, strings.Split(message.Text, "\n")...)
	sort.Slice(hidden, func(i, j int) bool { return len(hidden[i]) > len(hidden[j]) })
	for _, s := range hidden {
		if s = strings.TrimSpace(s); s != "" {
			text = replaceFold(text, s, "[redacted]")
		}
	}
	return text
}

// replaceFold replaces every case-insensitive occurrence of old in s.
func replaceFold(s, old, replacement string) string {
	lowerS, lowerOld := strings.ToLower(s), strings.ToLower(old)
	if len(lowerS) != len(s) || len(lowerOld) != len(old) {
		return strings.ReplaceAll(s, old, replacement) // case mapping changed lengths
	}
	var b strings.Builder
	for {
		i := strings.Index(lowerS, lowerOld)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(replacement)
		s, lowerS = s[i+len(old):], lowerS[i+len(old):]
	}
}
