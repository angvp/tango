package input

import "strings"

// Placeholders lists the names a route pattern captures: "id" for {id} and
// {id:[0-9]+}, and "*" for a trailing wildcard.
func Placeholders(pattern string) []string {
	var names []string
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '{':
			end := MatchingBrace(pattern, i)
			if end < 0 {
				return names
			}
			name, _, _ := strings.Cut(pattern[i+1:end], ":")
			names = append(names, name)
			i = end
		case '*':
			names = append(names, "*")
		}
	}
	return names
}

// MatchingBrace returns the index of the "}" closing the "{" at open, allowing
// nested braces in a regular expression such as {id:[0-9]{3}}. It is -1 when
// there is none.
func MatchingBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
