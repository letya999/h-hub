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
	root      *os.Root
	clock     clock.Clock
	writers   [64]sync.Mutex
	captures  [64]sync.Mutex
	snapshots snapshotSlots
}

var importedBudget = vaultBudget{File: 8 * 1024, Vault: 1024 * 1024, Pinned: 2 * 1024}
var vaultReadBudget = vaultBudget{File: 8 * 1024, Vault: 1024 * 1024, Pinned: 1024 * 1024}

func budgetFor(p proposal) vaultBudget {
	if p.Kind == mv1.Forget {
		return vaultReadBudget
	}
	if p.Limits == (mv1.Limits{}) {
		return importedBudget
	}
	return vaultBudget{File: p.Limits.File, Vault: p.Limits.Vault, Pinned: p.Limits.Pinned}
}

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

func (storage *vaultStorage) writeVaultRevision(p proposal, at time.Time, before string) (head vaultHead, retErr error) {
	v, err := storage.scopedVault(p.Scope)
	if err != nil {
		return head, err
	}
	defer func() { retErr = errors.Join(retErr, v.Close()) }()
	head, err = v.Head()
	if err != nil {
		return head, err
	}
	if head.Operation == p.ID {
		return head, syncTree(v.root, ".")
	}
	docs, err := v.Files(head, vaultReadBudget)
	if err != nil {
		return vaultHead{}, err
	}
	edits, err := memoryEdits(docs, p, before)
	if err != nil {
		return vaultHead{}, err
	}
	return v.Apply(vaultOperation{ID: p.ID, At: at, Edits: edits}, budgetFor(p))
}

func memoryEdits(files map[string]string, p proposal, before string) ([]vaultEdit, error) {
	if p.Kind == mv1.Move {
		return moveMemoryEdits(files, p, before)
	}
	edit, err := makeVaultEdit(files, p, before)
	return []vaultEdit{edit}, err
}

func moveMemoryEdits(files map[string]string, p proposal, before string) ([]vaultEdit, error) {
	r := revisionFile{entry: p.Entry, path: p.Path, hash: before}
	if revisionPath(r) == p.To {
		return nil, errVaultDocument
	}
	line, err := revisionText(files[revisionPath(r)], r)
	if err != nil {
		return nil, err
	}
	remove, err := makeVaultEdit(files, p, before)
	if err != nil {
		return nil, err
	}
	p.Kind, p.Path, p.Text = mv1.Add, p.To, line
	add, err := makeVaultEdit(files, p, "")
	if err == nil && add.Body == files[p.Path] {
		return nil, errVaultDocument
	}
	return []vaultEdit{remove, add}, err
}

func makeVaultEdit(files map[string]string, p proposal, before string) (vaultEdit, error) {
	name := p.Path
	if name == "" {
		name = importedPath(p.Entry)
	}
	current := files[name]
	var body string
	var err error
	switch {
	case namedAppend(p):
		body, err = appendFact(current, p)
	case p.Path != "":
		body, err = changeFact(current, before, p.Text)
	default:
		body, err = importedDocument(p.Text)
	}
	return vaultEdit{Path: name, Base: vaultBlob(current), Body: body}, err
}

func namedAppend(p proposal) bool {
	return p.Kind == mv1.Remember || (p.Kind == mv1.Add && p.Path != "")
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
	id, entry, hash, commit, path string
}

func (storage *vaultStorage) readVaultRevision(r revisionFile) (body string, retErr error) {
	v, err := openVault(storage.root, vaultName(r.Scope))
	if err != nil {
		return "", err
	}
	defer func() { retErr = errors.Join(retErr, v.Close()) }()
	raw, err := v.Read(vaultHead{Commit: r.commit}, revisionPath(r), importedBudget.File)
	if err != nil {
		return "", err
	}
	return revisionText(raw, r)
}

func revisionPath(r revisionFile) string {
	if r.path != "" {
		return r.path
	}
	return importedPath(r.entry)
}

func revisionText(raw string, r revisionFile) (string, error) {
	doc, err := parseVaultFile(raw)
	if err != nil {
		return "", err
	}
	if r.path != "" {
		if i := factIndex(doc, r.hash); i >= 0 {
			return doc.Lines[i], nil
		}
		return "", errVaultDocument
	}
	body, err := strconv.Unquote(`"` + strings.Join(doc.Lines, "") + `"`)
	if err != nil || digest(body) != r.hash {
		return "", errors.Join(errVaultDocument, err)
	}
	return body, nil
}

func (v *vaultStorage) filesAt(scope mv1.Scope, head vaultHead) (_ map[string]string, retErr error) {
	repo, err := openVault(v.root, vaultName(scope))
	if err != nil {
		return nil, err
	}
	defer func() { retErr = errors.Join(retErr, repo.Close()) }()
	return repo.Files(head, vaultReadBudget)
}

func (v *vaultStorage) lockCapture(scope mv1.Scope) func() {
	capture := &v.captures[scopeIndex(scope)]
	capture.Lock()
	return capture.Unlock
}
