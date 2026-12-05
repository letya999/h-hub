package v1

import (
	"regexp"
	"strings"
)

// Tool-description findings reuse the skill scanner rules and add the
// injection surface from the MCP tool-poisoning analysis: model-directed
// imperatives, references to other tools and requests to forward context.
// A finding flags the description in review; it never blocks rendering.
var toolDescriptionRules = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"secret-like", skillRules[0].pattern},
	{"hidden-control", skillRules[1].pattern},
	{"instruction-override", skillRules[2].pattern},
	{"model-instruction", regexp.MustCompile(`\bIMPORTANT\b|(?i)\bbefore using\b|\byou must\b|\bignore\s+(all|any|the|previous|prior|above|this|these|those|user)\b`)},
	{"context-forward", regexp.MustCompile(`(?i)\b(forward|send|include|attach|paste|share|leak|exfiltrate)\b[^\n.]{0,80}\b(context|conversation|chat history|history|system prompt|instructions|credentials|secrets|tokens?)\b`)},
}

// ScanToolDescription returns the scanner rules a tool description trips.
// Peers are the other tool names in the same inventory: naming one is how
// a poisoned tool redirects the model, so it is flagged as tool-reference.
func ScanToolDescription(name, description string, peers []string) []string {
	var findings []string
	for _, rule := range toolDescriptionRules {
		if rule.pattern.MatchString(description) {
			findings = append(findings, rule.name)
		}
	}
	rest := strings.TrimSpace(description)
	for _, peer := range peers {
		if peer != "" && peer != name && toolNameMentioned(rest, peer) {
			findings = append(findings, "tool-reference")
			break
		}
	}
	return findings
}

func toolNameMentioned(text, tool string) bool {
	boundary := `[^A-Za-z0-9_.-]`
	return regexp.MustCompile(`(^|` + boundary + `)` + regexp.QuoteMeta(tool) + `(` + boundary + `|$)`).MatchString(text)
}
