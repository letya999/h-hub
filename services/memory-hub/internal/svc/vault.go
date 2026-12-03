package svc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	"github.com/letya999/h-hub/shared/clock"
)

type vaultStorage struct {
	root    *os.Root
	clock   clock.Clock
	writers [64]sync.Mutex
}

var importedBudget = vaultBudget{File: 8 * 1024, Vault: 1024 * 1024, Pinned: 2 * 1024}

func vaultName(scope mv1.Scope) string {
	return "space-" + digest(digest(scope.Owner)+digest(scope.Space))
}

func importedPath(entry string) string { return "notes/fact-" + entry + ".md" }

func (storage *vaultStorage) scopedVault(scope mv1.Scope) (*vaultRepository, error) {
	name := vaultName(scope)
	v, err := openVault(storage.root, name)
	if errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errVaultDocument) {
		return createVault(storage.root, name)
	}
	return v, err
}

func (storage *vaultStorage) writeVaultRevision(p proposal, at time.Time) (head vaultHead, retErr error) {
	v, err := storage.scopedVault(p.Scope)
	if err != nil {
		return head, err
	}
	defer func() { retErr = errors.Join(retErr, v.Close()) }()
	head, err = v.Head()
	if err != nil {
		return head, err
	}
	name := importedPath(p.Entry)
	if !mv1.ValidRevision(p.Entry) {
		return vaultHead{}, errVaultDocument
	}
	docs, err := v.Files(head, importedBudget)
	if err != nil {
		return vaultHead{}, err
	}
	body, err := importedDocument(p.Text)
	if err != nil {
		return vaultHead{}, err
	}
	edit := vaultEdit{Path: name, Base: vaultBlob(docs[name]), Body: body}
	return v.Apply(vaultOperation{ID: p.ID, At: at, Edits: []vaultEdit{edit}}, importedBudget)
}

func (storage *vaultStorage) currentVaultHead(scope mv1.Scope) (head vaultHead, retErr error) {
	v, err := openVault(storage.root, vaultName(scope))
	if errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errVaultDocument) {
		return head, nil
	}
	if err != nil {
		return head, fmt.Errorf("read scoped head: %w", err)
	}
	defer func() { retErr = errors.Join(retErr, v.Close()) }()
	return v.Head()
}

func importedDocument(text string) (string, error) {
	if text == "" {
		return "", nil
	}
	escaped := strconv.Quote(text)
	quoted := []rune(escaped[1 : len(escaped)-1])
	doc := vaultDocument{Summary: "Previously published memory"}
	for len(quoted) > 0 {
		n := min(250, len(quoted))
		doc.Lines = append(doc.Lines, escapeBoundaries(quoted[:n]))
		quoted = quoted[n:]
	}
	return doc.Encode()
}

func escapeBoundaries(runes []rune) string {
	var b strings.Builder
	for i, r := range runes {
		if (i == 0 || i == len(runes)-1) && unicode.IsSpace(r) {
			b.WriteString(`\u` + strconv.FormatUint(uint64(r)|0x10000, 16)[1:])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type revisionFile struct {
	mv1.Scope
	id, entry, hash, commit string
}

func (storage *vaultStorage) readVaultRevision(r revisionFile) (body string, retErr error) {
	v, err := openVault(storage.root, vaultName(r.Scope))
	if err != nil {
		return "", err
	}
	defer func() { retErr = errors.Join(retErr, v.Close()) }()
	raw, err := v.Read(vaultHead{Commit: r.commit}, importedPath(r.entry), importedBudget.File)
	if err != nil {
		return "", err
	}
	doc, err := parseVaultFile(raw)
	if err != nil {
		return "", err
	}
	body, err = strconv.Unquote(`"` + strings.Join(doc.Lines, "") + `"`)
	if err != nil || digest(body) != r.hash {
		return "", errors.Join(errVaultDocument, err)
	}
	return body, nil
}
