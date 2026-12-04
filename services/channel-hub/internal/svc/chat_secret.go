package svc

import (
	"math"
	"regexp"
	"slices"
)

var (
	secretAssignment = regexp.MustCompile(`(?m)^[A-Z_][A-Z0-9_]{1,}=[^\s]{4,}`)
	knownChatSecret  = regexp.MustCompile(`\b(?:ghp_|github_pat_|sk-ant-|sk-|xox[bpa]-|glpat-)[A-Za-z0-9_-]{16,}\b|\bAKIA[A-Z0-9]{16}\b|\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b|-----BEGIN [A-Z0-9 ]+-----`)
	tokenCandidates  = regexp.MustCompile(`[A-Za-z0-9_+/=-]{32,}`)
)

func containsChatSecret(text string) bool {
	return secretAssignment.MatchString(text) || knownChatSecret.MatchString(text) ||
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
