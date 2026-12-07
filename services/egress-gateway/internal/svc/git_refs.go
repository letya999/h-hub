package svc

import (
	"encoding/base64"
	"io"
	"regexp"
	"slices"
	"strings"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const gitObject = `(?:[a-f0-9]{40}|[a-f0-9]{64})`
const gitRef = `refs/[a-zA-Z0-9_./-]{1,240}`

var gitHead = regexp.MustCompile(`^(?:` + gitObject + `|ref: ` + gitRef + `)\n$`)
var gitAdvertisement = regexp.MustCompile(`^(?:` + gitObject + `\t` + gitRef + `(?:\^\{\})?\n)+$`)

func readGitRefs(body io.Reader, route string, fields []string) (string, error) {
	raw, err := readConnectorBody(body)
	if err != nil {
		return "", err
	}
	valid := gitAdvertisement
	if strings.HasSuffix(route, "/HEAD") {
		valid = gitHead
	}
	if !valid.Match(raw) {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	text := string(raw)
	if slices.ContainsFunc(fields, func(secret string) bool {
		return secret != "" && (strings.Contains(text, secret) ||
			strings.Contains(text, base64.RawURLEncoding.EncodeToString([]byte(secret))))
	}) {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return text, nil
}
