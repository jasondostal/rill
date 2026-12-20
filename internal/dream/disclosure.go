package dream

import (
	"regexp"
	"strings"
)

// Match the credential itself, regardless of the project's vocabulary.
// A record about rotating a key or choosing a host is still reviewable.
// Split BEFORE chunking so a token split across two passages cannot leak.
var privateValues = regexp.MustCompile(strings.Join([]string{
	`\bmemory:[\x60⟨]?\d{8}T\d{6}\.\d+Z[\x60⟩]?`,
	`\bauth_token:[\x60⟨]?[a-zA-Z0-9._/-]+[\x60⟩]?`,
	`(?is:-----BEGIN [A-Z0-9 -]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 -]*PRIVATE KEY-----|\z))`,
	`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`,
	`\b(?:sk-|gh[pousr]_|github_pat_|xox[abprs]-|glpat-|AIza|eyJ)[A-Za-z0-9_.=-]{12,}`,
	`(?i:\b(?:bearer|basic)\s+[a-z0-9.+/=_-]{10,})`,
	`(?i:\b[a-z][a-z0-9+.-]*://[^\s/@]+:[^\s/@]+@)`,
	`(?i:[?&](?:sig|token|access_token|apikey|api_key|auth|key|password|code|secret|x-amz-signature)=[^&\s]+)`,
	// Notes sometimes describe credentials in prose, including tentative
	// values in quotes or parentheses. Check before the assignment form,
	// which could consume only "password is the" and leave a value behind.
	// A local test fixture may be recorded as a login pair without
	// spelling out "password". Anchor the pair to account language so
	// filenames and ordinary project paths still reach the reviewer.
	`(?i:\b(?:account|credentials?|login|test user|user(?:name)?/pass(?:word)?)\b(?:[ \t]+(?:created|added|set up|made|for|in|at|on|named|is|was|with|[\w.-]+\.db)){0,7}(?:[ \t]*[:=(“‘\x60"'][ \t“‘\x60"']*[\w.@+-]{1,80}[ \t]*[/:]|[ \t]+[\w.@+-]{1,80}[ \t]*/)[ \t]*[^\s”’"'\x60)]+)`,
	`(?i:\b(?:pass(?:word|wd|phrase)|pwd|(?:api|secret)[ _-]?key|(?:admin(?:istrator)?|service) account|login credentials?)\b[\s:=,–—-]+(?:(?:it|is|was|may|might|could|still|currently|probably|possibly|set|to|be|of|the|a|weak|old|new|default|temporary|provisional|initial|value)\s+){0,8}(?:"[^"\n\r]+"|'[^'\n\r]+'|“[^”\n\r]+”|‘[^’\n\r]+’|\x60[^\x60\n\r]+\x60|\([^\s()]{3,}\)))`,
	`(?i:\b(?:[\w.-]+[_-])?(?:api[ _-]?key|secret[ _-]?(?:access[ _-]?)?key|password|passwd|pwd|secret|token|passphrase|cookie|private[ _-]?key|client[ _-]?secret|connectionstring|totp|otp)["']?\s*(?:[=:]|\bis\b)\s*(?:"[^"\n]+"|'[^'\n]+'|[^\s,;]+))`,
	`(?i:(?:^|\s)--(?:password|api-key|token|secret)(?:=|\s+)\S+)`,
	`\b(?:[0-9]{3}[- ]?[0-9]{2}[- ]?[0-9]{4}|[0-9]{4}(?:[- ]?[0-9]{4}){3})\b`,
	`[a-zA-Z0-9_=-]{40,}`,
}, "|"))

func disclosedParts(s string) []string {
	return privateValues.Split(s, -1)
}

// A credential-only record has no passage to send. Keep it out of the
// worker queue so it cannot cause repeated route failures for other notes.
var leadingValue = regexp.MustCompile("^(?:" + privateValues.String() + ")")

func hasPassage(text string) bool {
	for text = strings.TrimSpace(text); text != ""; {
		value := leadingValue.FindString(text)
		if value == "" {
			return true
		}
		text = strings.TrimSpace(text[len(value):])
	}
	return false
}
