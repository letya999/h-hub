package svc

import (
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	errVaultDocument = errors.New("invalid memory document")
	errVaultBudget   = errors.New("memory vault budget exceeded")
	pathPattern      = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)?\.md$`)
	controlPattern   = regexp.MustCompile(`[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]`)
)

const header = "---\nsummary: "

type vaultDocument struct {
	Summary string
	Lines   []string
}

type vaultBudget struct {
	File   int
	Vault  int
	Pinned int
}

func validVaultPath(name string) bool {
	return len(name) <= 128 && pathPattern.MatchString(name)
}

func parseVaultFile(raw string) (vaultDocument, error) {
	contents, ok := strings.CutPrefix(raw, header)
	if !ok {
		return vaultDocument{}, errVaultDocument
	}
	summary, body, ok := strings.Cut(contents, "\n---\n")
	if !ok || !validText(summary, 120) {
		return vaultDocument{}, errVaultDocument
	}
	if !strings.HasSuffix(body, "\n") {
		return vaultDocument{}, errVaultDocument
	}
	doc := vaultDocument{Summary: summary}
	for row := range strings.SplitSeq(strings.TrimSuffix(body, "\n"), "\n") {
		line, bullet := strings.CutPrefix(row, "- ")
		if !bullet || !validText(line, 280) {
			return vaultDocument{}, errVaultDocument
		}
		doc.Lines = append(doc.Lines, line)
	}
	return doc, nil
}

func (d vaultDocument) Encode() (string, error) {
	if !validText(d.Summary, 120) || len(d.Lines) == 0 {
		return "", errVaultDocument
	}
	var b strings.Builder
	b.WriteString(header + d.Summary + "\n---\n")
	for _, line := range d.Lines {
		if !validText(line, 280) {
			return "", errVaultDocument
		}
		b.WriteString("- " + line + "\n")
	}
	return b.String(), nil
}

func validText(text string, maxLength int) bool {
	return text != "" && text == strings.TrimSpace(text) && utf8.ValidString(text) &&
		utf8.RuneCountInString(text) <= maxLength && !controlPattern.MatchString(text)
}

func (b vaultBudget) Check(files map[string]string) error {
	if !b.valid() {
		return fs.ErrInvalid
	}
	var used vaultUsage
	for name, raw := range files {
		if !validVaultPath(name) {
			return errVaultDocument
		}
		if err := used.add(b, name, len(raw)); err != nil {
			return err
		}
	}
	return nil
}

func (b vaultBudget) valid() bool {
	return b.File > 0 && b.Vault >= b.File && b.Pinned > 0 && b.Pinned <= b.Vault
}

type vaultUsage struct{ total, pinned int }

func (u *vaultUsage) add(b vaultBudget, name string, size int) error {
	u.total += size
	if strings.HasPrefix(name, "pinned/") {
		u.pinned += size
	}
	if size > b.File || u.total > b.Vault || u.pinned > b.Pinned {
		return errVaultBudget
	}
	return nil
}
