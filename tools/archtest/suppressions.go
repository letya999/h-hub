package archtest

import (
	_ "embed"
	"fmt"
	"go/ast"
	"gopkg.in/yaml.v3"
	"regexp"
	"strings"
)

//go:embed suppression_ceilings.yaml
var suppressionCeilings []byte

var directive = regexp.MustCompile("^//[ \t]*nolint(?::([a-z0-9_,]+))?(?:[ \t]|$)")

func suppressionLimits() (map[string]map[string]int, error) {
	var limits map[string]map[string]int
	if err := yaml.Unmarshal(suppressionCeilings, &limits); err != nil {
		return nil, fmt.Errorf("decode suppression ceilings: %w", err)
	}
	return limits, nil
}

func checkSuppressions(file string, groups []*ast.CommentGroup, limits map[string]int) error {
	found := map[string]int{}
	for _, group := range groups {
		for _, comment := range group.List {
			match := directive.FindStringSubmatch(comment.Text)
			if match == nil {
				continue
			}
			for _, name := range strings.Split(match[1], ",") {
				found[name]++
				if found[name] > limits[name] {
					return fmt.Errorf("archtest: %s has %d nolint:%s directives, max %d", file, found[name], name, limits[name])
				}
			}
		}
	}
	return nil
}
