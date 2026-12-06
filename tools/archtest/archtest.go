// Package archtest holds the AST checks of enforcement.md section 3
// that lint rules cannot express: per-type method and struct-field
// ceilings and the per-service line budget.
package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxMethods   = 20
	maxFields    = 20
	brokenPrefix = "testdata/broken"
)

type lineBudget struct {
	prod int
	test int
}

// budgets accounts every Go file to exactly one path prefix. Budgets are
// measured facts; the ratchet refuses both growth and stale slack.
var budgets = map[string]lineBudget{
	"cmd/cellinit":                        {prod: 2484, test: 425},
	"cmd/hubctl":                          {prod: 2056, test: 74},
	"cmd/keydist":                         {prod: 287, test: 95},
	"contracts/channel":                   {prod: 301, test: 49},
	"contracts/cred":                      {prod: 1602, test: 51},
	"contracts/egress":                    {prod: 1594, test: 239},
	"contracts/harness":                   {prod: 277, test: 26},
	"contracts/identity":                  {prod: 726, test: 0},
	"contracts/memory":                    {prod: 379, test: 0},
	"contracts/model":                     {prod: 306, test: 26},
	"contracts/ownerreq":                  {prod: 658, test: 26},
	"contracts/spawn":                     {prod: 994, test: 26},
	"contracts/task":                      {prod: 587, test: 26},
	"contracts/toolhub":                   {prod: 4225, test: 468},
	"contracts/worker":                    {prod: 1737, test: 333},
	"internal/descriptor":                 {prod: 1064, test: 311},
	"services/channel-hub":                {prod: 3322, test: 1541},
	"services/credential-broker":          {prod: 5951, test: 3014},
	"services/egress-gateway":             {prod: 4200, test: 2708},
	"services/harness-runtime":            {prod: 2342, test: 723},
	"services/identity-hub":               {prod: 965, test: 461},
	"services/ingress-gateway":            {prod: 755, test: 325},
	"services/memory-hub":                 {prod: 3246, test: 792},
	"services/model-gateway":              {prod: 766, test: 328},
	"services/spawn-controller":           {prod: 7441, test: 2013},
	"services/task-engine":                {prod: 2209, test: 1135},
	"services/tool-hub":                   {prod: 7509, test: 2973},
	"services/tool-hub/internal/ownerreq": {prod: 780, test: 0},
	"shared/auth":                         {prod: 195, test: 137},
	"shared/clock":                        {prod: 30, test: 19},
	"shared/edges":                        {prod: 103, test: 57},
	"shared/endpoints":                    {prod: 96, test: 31},
	"shared/errors":                       {prod: 127, test: 87},
	"shared/fsm":                          {prod: 1141, test: 766},
	"shared/httpapi":                      {prod: 473, test: 183},
	"shared/lifecycle":                    {prod: 70, test: 45},
	"shared/locale":                       {prod: 553, test: 124},
	"shared/log":                          {prod: 138, test: 55},
	"shared/peertls":                      {prod: 197, test: 79},
	"shared/proctree":                     {prod: 32, test: 41},
	"shared/seal":                         {prod: 79, test: 111},
	"shared/secretscan":                   {prod: 39, test: 42},
	"shared/store":                        {prod: 633, test: 175},
	"shared/testkit":                      {prod: 532, test: 66},
	"shared/workspacefs":                  {prod: 301, test: 0},
	"test/e2e":                            {prod: 447, test: 10373},
	"test/fixtures":                       {prod: 20, test: 0},
	"test/reference":                      {prod: 257, test: 121},
	"test/scripted-model":                 {prod: 454, test: 119},
	"tools/archtest":                      {prod: 344, test: 33},
	"tools/backup":                        {prod: 74, test: 331},
	"tools/descriptor":                    {prod: 110, test: 0},
	"tools/devenv":                        {prod: 131, test: 0},
	"tools/gates":                         {prod: 2320, test: 642},
	"tools/hermes":                        {prod: 0, test: 45},
	"tools/meta":                          {prod: 0, test: 203},
	"tools/proof":                         {prod: 0, test: 86},
	"tools/recovery":                      {prod: 283, test: 108},
	"tools/skill-transfer":                {prod: 660, test: 390},
	"tools/testdocker":                    {prod: 0, test: 144},
	"tools/tracecheck":                    {prod: 60, test: 0},
}

// Check runs all AST checks over root.
func Check(root string) error {
	fset := token.NewFileSet()
	types := map[string]*typeInfo{}
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return fmt.Errorf("archtest rel: %w", err)
		}
		if skip(filepath.ToSlash(rel), d) {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		files = append(files, p)
		return collect(fset, p, filepath.ToSlash(filepath.Dir(rel)), types)
	})
	if err != nil {
		return fmt.Errorf("archtest walk: %w", err)
	}
	for _, t := range types {
		if err := t.check(); err != nil {
			return err
		}
	}
	return budgetLines(root, files, budgets)
}

// skip reports whether a walk path is excluded (.git, broken examples).
func skip(rel string, d fs.DirEntry) bool {
	if d.IsDir() && rel == ".git" {
		return true
	}
	return rel == brokenPrefix || strings.HasPrefix(rel, brokenPrefix+"/")
}

type typeInfo struct {
	name    string
	methods int
	fields  int
}

func (t *typeInfo) check() error {
	if t.methods > maxMethods {
		return fmt.Errorf("archtest: type %s has %d methods, max %d", t.name, t.methods, maxMethods)
	}
	if t.fields > maxFields {
		return fmt.Errorf("archtest: type %s has %d fields, max %d", t.name, t.fields, maxFields)
	}
	return nil
}

var contractFileIO = map[string]bool{
	"Create": true, "CreateTemp": true, "Lstat": true, "Mkdir": true,
	"MkdirAll": true, "Open": true, "OpenFile": true, "ReadDir": true,
	"ReadFile": true, "Stat": true, "WriteFile": true,
}

// checkContractIO keeps wire contracts free of filesystem input. Unix
// socket setup is transport code; ordinary files are deployment input
// and belong in service config loaders.
func checkContractIO(path, dir string, f *ast.File) error {
	if !strings.HasPrefix(dir, "contracts/") {
		return nil
	}
	var found string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || found != "" {
			return true
		}
		if name := osFileInput(call); name != "" {
			found = name
		}
		return true
	})
	if found != "" {
		return fmt.Errorf("archtest: contract file %s uses filesystem input %s", path, found)
	}
	return nil
}

func osFileInput(call *ast.CallExpr) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !contractFileIO[sel.Sel.Name] {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != "os" {
		return ""
	}
	return "os." + sel.Sel.Name
}

// collect parses one file and accumulates method/field counts. Types
// are keyed by directory so same-named types in different packages are
// counted separately — the rule is per-type, not per-identifier.
func collect(fset *token.FileSet, path, dir string, types map[string]*typeInfo) error {
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("archtest parse %s: %w", path, err)
	}
	if err := checkContractIO(path, dir, f); err != nil {
		return err
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			addMethod(types, dir, d)
		case *ast.GenDecl:
			addStruct(types, dir, d)
		}
	}
	return nil
}

func addMethod(types map[string]*typeInfo, dir string, d *ast.FuncDecl) {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return
	}
	expr := d.Recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	id, ok := expr.(*ast.Ident)
	if !ok {
		return
	}
	info(types, dir+"/"+id.Name).methods++
}

func addStruct(types map[string]*typeInfo, dir string, d *ast.GenDecl) {
	for _, spec := range d.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok {
			continue
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			continue
		}
		t := info(types, dir+"/"+ts.Name.Name)
		for _, f := range st.Fields.List {
			if len(f.Names) == 0 {
				t.fields++
				continue
			}
			t.fields += len(f.Names)
		}
	}
}

func info(types map[string]*typeInfo, name string) *typeInfo {
	t, ok := types[name]
	if !ok {
		t = &typeInfo{name: name}
		types[name] = t
	}
	return t
}

// budgetLines enforces coverage, ceiling and ratchet for every Go file.
func budgetLines(root string, files []string, table map[string]lineBudget) error {
	use := map[string]*lineBudget{}
	for _, p := range files {
		if err := accountLineFile(root, p, use); err != nil {
			return err
		}
	}
	keys := make([]string, 0, len(table))
	for key := range table {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		u := use[key]
		if u == nil {
			u = &lineBudget{}
		}
		if err := checkLineBudget(key, *u, table[key]); err != nil {
			return err
		}
	}
	return nil
}

func checkLineBudget(key string, got, budget lineBudget) error {
	if err := checkLineKind(key, "production", got.prod, budget.prod); err != nil {
		return err
	}
	return checkLineKind(key, "test", got.test, budget.test)
}

func accountLineFile(root, p string, use map[string]*lineBudget) error {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return fmt.Errorf("archtest rel: %w", err)
	}
	rel = filepath.ToSlash(rel)
	key := budgetKey(rel)
	if key == "" {
		return fmt.Errorf("archtest: Go file %s has no line-budget entry", rel)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return fmt.Errorf("archtest read %s: %w", p, err)
	}
	u := use[key]
	if u == nil {
		u = &lineBudget{}
		use[key] = u
	}
	n := strings.Count(string(data), "\n")
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	if strings.HasSuffix(rel, "_test.go") {
		u.test += n
	} else {
		u.prod += n
	}
	return nil
}

// budgetKey chooses the most specific declared prefix, so a nested budget
// owns its files instead of also charging them to its parent.
func budgetKey(rel string) string {
	best := ""
	for prefix := range budgets {
		if (rel == prefix || strings.HasPrefix(rel, prefix+"/")) && len(prefix) > len(best) {
			best = prefix
		}
	}
	return best
}

func checkLineKind(key, kind string, got, budget int) error {
	if got > budget {
		return fmt.Errorf("archtest: %s has %d %s lines, budget %d", key, got, kind, budget)
	}
	if budget > 0 && budget*100 >= got*103 {
		return fmt.Errorf("archtest: %s %s budget %d is at least 3%% above fact %d; lower the budget to %d", key, kind, budget, got, got)
	}
	return nil
}
