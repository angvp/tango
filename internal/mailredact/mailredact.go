// Package mailredact hides what a mail sender's error must not repeat.
package mailredact

import (
	"sort"
	"strings"
	"unicode/utf8"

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
	var b strings.Builder
	for {
		start, end, found := indexFold(s, old)
		if !found {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:start])
		b.WriteString(replacement)
		s = s[end:]
	}
}

// indexFold finds the first s[start:end] equal to old whatever its case. It
// compares as many runes as old has, not bytes, because a letter and its other
// case can differ in length.
func indexFold(s, old string) (start, end int, found bool) {
	for range utf8.RuneCountInString(old) {
		if end == len(s) {
			return 0, 0, false
		}
		end += runeLen(s[end:])
	}
	for !strings.EqualFold(s[start:end], old) {
		if end == len(s) {
			return 0, 0, false
		}
		start += runeLen(s[start:])
		end += runeLen(s[end:])
	}
	return start, end, true
}

func runeLen(s string) int {
	_, size := utf8.DecodeRuneInString(s)
	return size
}
