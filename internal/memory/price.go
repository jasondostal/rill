package memory

import (
	"regexp"
	"strings"
)

// Ordinary word search strips punctuation. An HTTP 200, a build number
// or a date cannot corroborate a $200 payment. Keep explicit recall
// results available for inspection even when an amount has no support.
const amount = `([0-9]+(?:,[0-9]{3})*(?:\.[0-9]+)?[kKmMbB]?)`

var (
	dollarQuery = regexp.MustCompile(`\$\s*` + amount + `\b`)
	dollarText  = regexp.MustCompile(`(?i)(?:\$|\bUSD\s*)\s*` + amount + `\b|\b` + amount + `\s*(?:dollars?|USD)\b`)
)

func amountKey(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, ",", ""))
	if strings.Contains(s, ".") {
		s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
	}
	return s
}

func missingPrice(query string, lists ...[]MemoryHit) bool {
	requested := dollarQuery.FindAllStringSubmatch(query, -1)
	if len(requested) == 0 {
		return false
	}
	amounts := make(map[string]bool)
	for _, m := range requested {
		amounts[amountKey(m[1])] = true
	}
	for _, hits := range lists {
		for _, h := range hits {
			for _, m := range dollarText.FindAllStringSubmatch(sourceBody(h), -1) {
				if amounts[amountKey(m[1]+m[2])] {
					return false
				}
			}
		}
	}
	return true
}
