package dream

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// SourcePassages splits a note into citable spans, preserving the wording
// and normalizing whitespace. Prefer whole sentences over hard cuts.
func SourcePassages(text string) []string {
	var out []string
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
			out = append(out, part)
		}
		s = s[end:]
	}
	return out
}

// The model selects a span by label. Attach its actual words locally.
func passages(n Note) map[string]string {
	rows := map[string]string{}
	for _, text := range []string{n.Text, n.Outcome} {
		for _, section := range disclosedParts(text) {
			for _, part := range SourcePassages(section) {
				rows[fmt.Sprintf("p%03d", len(rows)+1)] = part
			}
		}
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
