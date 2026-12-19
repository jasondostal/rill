package dream

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// The model selects a span by label. It cannot retype, normalize or invent
// the words attributed to a source. Attach the actual words locally before
// the verification pass. Prefer whole sentences over hard cuts.
func passages(n Note) map[string]string {
	rows := map[string]string{}
	add := func(text string) {
		for s := []rune(clean(text)); len(s) > 0; {
			end := min(420, len(s))
			if end < len(s) {
				word := end
				for j := end; j >= 100; j-- {
					if !unicode.IsSpace(s[j]) {
						continue
					}
					if word == end {
						word = j
					}
					if strings.ContainsRune(".!?", s[j-1]) {
						word = j
						break
					}
				}
				end = word
			}
			part := strings.TrimSpace(string(s[:end]))
			if part != "" {
				rows[fmt.Sprintf("p%03d", len(rows)+1)] = part
			}
			s = s[end:]
		}
	}
	add(n.Text)
	if n.Outcome != "" {
		add(n.Outcome)
	}
	return rows
}

// Accept the same numbered passage with or without zero padding. An
// unknown label fails validation even if it looks like a valid quote.
func resolvePassage(parts map[string]string, label string) string {
	if digits, ok := strings.CutPrefix(label, "p"); ok && len(digits) <= 3 {
		if i, err := strconv.ParseUint(digits, 10, 16); err == nil && i > 0 {
			if part, ok := parts[fmt.Sprintf("p%03d", i)]; ok {
				return part
			}
		}
	}
	return ""
}
