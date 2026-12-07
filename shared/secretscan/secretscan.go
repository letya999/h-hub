package secretscan

import (
	"math"
	"regexp"
	"slices"
)

var (
	dotenvFile      = regexp.MustCompile(`(?m)^\s*(?:export\s+)?[A-Z_][A-Z0-9_]{1,}\s*=\s*[^\s]{4,}(?:\r?\n\s*(?:export\s+)?[A-Z_][A-Z0-9_]{1,}\s*=\s*[^\s]{4,})+`)
	dotenvSecret    = regexp.MustCompile(`\b[A-Z0-9_]*(?:PASSWORD|PASSWD|SECRET|TOKEN|API_KEY|CREDENTIAL)[A-Z0-9_]*\s*=\s*[^\s]{4,}|\b[A-Z0-9]+_KEY\s*=\s*[^\s]{4,}`)
	namedSecret     = regexp.MustCompile(`(?i)(?:password|passwd|secret|token|api[_ -]?key|пароль)\s*[:=]\s*(\S+)`)
	knownSecret     = regexp.MustCompile(`(?i:\bbearer\s+\S{8,})|://[^\s:/]+:[^\s/@]+@|\b(?:gh[pousr]_|github_pat_|glpat-|sk-(?:ant-|proj-)?|xox[baprs]-)[A-Za-z0-9_-]{12,}\b|\bAKIA[A-Z0-9]{16}\b|\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b|\b[0-9]{7,12}:[A-Za-z0-9_-]{25,}\b|cred://|-----BEGIN [A-Z0-9 ]+-----`)
	wordlike        = regexp.MustCompile(`^\p{L}+(?:[- ]\p{L}+)*$`)
	tokenCandidates = regexp.MustCompile(`[A-Za-z0-9_+/=-]{32,}`)
)

func Contains(text string) bool {
	return dotenvFile.MatchString(text) || dotenvSecret.MatchString(text) || knownSecret.MatchString(text) ||
		slices.ContainsFunc(tokenCandidates.FindAllString(text, -1), highEntropyToken) ||
		slices.ContainsFunc(namedSecret.FindAllStringSubmatch(text, -1), func(m []string) bool {
			return len(m[1]) >= 8 && !wordlike.MatchString(m[1])
		})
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
