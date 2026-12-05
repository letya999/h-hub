// Package secretscan owns the single detector for credential-shaped user text.
package secretscan

import (
	"math"
	"regexp"
	"slices"
)

var (
	dotenvFile      = regexp.MustCompile(`(?m)^\s*(?:export\s+)?[A-Z_][A-Z0-9_]{1,}\s*=\s*[^\s]{4,}(?:\r?\n\s*(?:export\s+)?[A-Z_][A-Z0-9_]{1,}\s*=\s*[^\s]{4,})+`)
	dotenvSecret    = regexp.MustCompile(`(?i)\b[A-Z0-9_]*(?:PASSWORD|PASSWD|SECRET|TOKEN|API[_-]?KEY|CREDENTIAL)[A-Z0-9_]*\s*=\s*[^\s]{4,}`)
	namedSecret     = regexp.MustCompile(`(?i)(?:password|passwd|secret|token|api[_ -]?key|пароль)\s*[:=]\s*\S+|://[^\s:/]+:[^\s/@]+@`)
	knownSecret     = regexp.MustCompile(`\b(?:gh[pousr]_|github_pat_|glpat-|sk-(?:ant-|proj-)?|xox[baprs]-)[A-Za-z0-9_-]{12,}\b|\bAKIA[A-Z0-9]{16}\b|\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b|\b[0-9]{7,12}:[A-Za-z0-9_-]{25,}\b|cred://|-----BEGIN [A-Z0-9 ]+-----`)
	tokenCandidates = regexp.MustCompile(`[A-Za-z0-9_+/=-]{32,}`)
)

// Contains reports whether text is credential-shaped. It covers pasted
// secrets, dotenv files and forwarded messages; the caller decides how its
// own domain refuses the input.
func Contains(text string) bool {
	return dotenvFile.MatchString(text) || dotenvSecret.MatchString(text) || namedSecret.MatchString(text) || knownSecret.MatchString(text) ||
		slices.ContainsFunc(tokenCandidates.FindAllString(text, -1), highEntropyToken)
}

func highEntropyToken(token string) bool {
	var counts [128]int
	for i := range len(token) {
		counts[token[i]]++
	}
	var entropy float64
	for _, count := range counts {
		if count > 0 {
			p := float64(count) / float64(len(token))
			entropy -= p * math.Log2(p)
		}
	}
	return entropy >= 4.2
}
