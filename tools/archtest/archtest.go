// Package archtest holds the AST checks of enforcement.md section 3
// that lint rules cannot express: per-type method and struct-field
// ceilings and the per-service line budget.
package archtest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
// measured facts; a ceiling refuses growth.
var budgets = map[string]lineBudget{
	"cmd/cellinit":                        {prod: 2517, test: 445},
	"cmd/hubctl":                          {prod: 2056, test: 74},
	"cmd/keydist":                         {prod: 287, test: 95},
	"contracts/channel":                   {prod: 299, test: 49},
	"contracts/cred":                      {prod: 1643, test: 51},
	"contracts/egress":                    {prod: 1606, test: 239},
	"contracts/harness":                   {prod: 277, test: 26},
	"contracts/identity":                  {prod: 726, test: 0},
	"contracts/memory":                    {prod: 379, test: 0},
	"contracts/model":                     {prod: 306, test: 26},
	"contracts/ownerreq":                  {prod: 658, test: 26},
	"contracts/spawn":                     {prod: 994, test: 26},
	"contracts/task":                      {prod: 587, test: 26},
	"contracts/toolhub":                   {prod: 4395, test: 603},
	"contracts/worker":                    {prod: 1747, test: 333},
	"internal/descriptor":                 {prod: 1064, test: 311},
	"services/channel-hub":                {prod: 3298, test: 1607},
	"services/credential-broker":          {prod: 6024, test: 3075},
	"services/egress-gateway":             {prod: 4880, test: 3037},
	"services/harness-runtime":            {prod: 2351, test: 731},
	"services/identity-hub":               {prod: 965, test: 461},
	"services/ingress-gateway":            {prod: 755, test: 325},
	"services/memory-hub":                 {prod: 3242, test: 792},
	"services/model-gateway":              {prod: 766, test: 328},
	"services/spawn-controller":           {prod: 7448, test: 2009},
	"services/task-engine":                {prod: 2211, test: 1135},
	"services/tool-hub":                   {prod: 7991, test: 3044},
	"services/tool-hub/internal/ownerreq": {prod: 808, test: 0},
	"shared/auth":                         {prod: 195, test: 137},
	"shared/clock":                        {prod: 30, test: 19},
	"shared/edges":                        {prod: 103, test: 57},
	"shared/endpoints":                    {prod: 96, test: 31},
	"shared/errors":                       {prod: 129, test: 87},
	"shared/fsm":                          {prod: 1161, test: 814},
	"shared/httpapi":                      {prod: 496, test: 200},
	"shared/lifecycle":                    {prod: 70, test: 45},
	"shared/locale":                       {prod: 582, test: 124},
	"shared/log":                          {prod: 151, test: 55},
	"shared/peertls":                      {prod: 197, test: 79},
	"shared/proctree":                     {prod: 32, test: 41},
	"shared/seal":                         {prod: 79, test: 111},
	"shared/secretscan":                   {prod: 39, test: 42},
	"shared/store":                        {prod: 633, test: 175},
	"shared/testkit":                      {prod: 532, test: 66},
	"shared/workspacefs":                  {prod: 301, test: 0},
	"test/e2e":                            {prod: 447, test: 10437},
	"test/fixtures":                       {prod: 20, test: 0},
	"test/reference":                      {prod: 257, test: 121},
	"test/scripted-model":                 {prod: 454, test: 119},
	"tools/archtest":                      {prod: 676, test: 86},
	"tools/backup":                        {prod: 74, test: 331},
	"tools/descriptor":                    {prod: 110, test: 0},
	"tools/devenv":                        {prod: 131, test: 0},
	"tools/gates":                         {prod: 2318, test: 616},
	"tools/hermes":                        {prod: 0, test: 45},
	"tools/meta":                          {prod: 0, test: 203},
	"tools/proof":                         {prod: 0, test: 86},
	"tools/recovery":                      {prod: 283, test: 108},
	"tools/skill-transfer":                {prod: 660, test: 390},
	"tools/testdocker":                    {prod: 0, test: 144},
	"tools/tracecheck":                    {prod: 60, test: 0},
}

// Check runs the type, contract and line ceilings over root.
func Check(root string) error {
	files, err := goFiles(root)
	if err != nil {
		return err
	}
	if err := checkShapes(root, files, shapeLimits); err != nil {
		return err
	}
	return budgetLines(root, files, budgets)
}

func goFiles(root string) ([]string, error) {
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
		if !d.IsDir() && strings.HasSuffix(p, ".go") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("archtest walk: %w", err)
	}
	return files, nil
}

type packageFile struct {
	dir  string
	file *ast.File
}

func checkShapes(root string, files []string, limits map[string]shapeLimit) error {
	suppressions, err := suppressionLimits()
	if err != nil {
		return err
	}
	types := typesByName{}
	fset := token.NewFileSet()
	names := map[string]string{}
	var parsed []packageFile
	for _, file := range files {
		pkg, err := parsePackageFile(root, file, fset, suppressions)
		if err != nil {
			return err
		}
		parsed = append(parsed, pkg)
		if !strings.HasSuffix(pkg.file.Name.Name, "_test") {
			names[pkg.dir] = pkg.file.Name.Name
		}
	}
	for _, pkg := range parsed {
		types.collect(pkg.dir, localImports(pkg.file, names), pkg.file)
	}
	counts := types.operationCounts()
	var violations error
	for _, name := range slices.Sorted(maps.Keys(types)) {
		violations = errors.Join(violations, types.check(name, counts[name], limits[name]))
	}
	return violations
}

func parsePackageFile(root, file string, fset *token.FileSet, suppressions map[string]map[string]int) (packageFile, error) {
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return packageFile{}, fmt.Errorf("archtest relative package: %w", err)
	}
	dir := filepath.ToSlash(filepath.Dir(rel))
	f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return packageFile{}, fmt.Errorf("archtest parse %s: %w", file, err)
	}
	if err := checkSuppressions(file, f.Comments, suppressions[filepath.ToSlash(rel)]); err != nil {
		return packageFile{}, err
	}
	if err := checkContractIO(file, dir, f); err != nil {
		return packageFile{}, err
	}
	if strings.HasSuffix(f.Name.Name, "_test") {
		dir += "/" + f.Name.Name
	}
	return packageFile{dir, f}, nil
}

// skip reports whether a walk path is excluded (.git, broken examples).
func skip(rel string, d fs.DirEntry) bool {
	if d.IsDir() && rel == ".git" {
		return true
	}
	return rel == brokenPrefix || strings.HasPrefix(rel, brokenPrefix+"/")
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

// budgetLines enforces coverage and ceilings for every Go file.
func budgetLines(root string, files []string, table map[string]lineBudget) error {
	used, err := countLines(root, files, table)
	if err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(table)) {
		if err := checkLineBudget(key, used[key], table[key]); err != nil {
			return err
		}
	}
	return nil
}

func countLines(root string, files []string, table map[string]lineBudget) (map[string]lineBudget, error) {
	used := map[string]lineBudget{}
	for _, file := range files {
		if err := accountLineFile(root, file, table, used); err != nil {
			return nil, err
		}
	}
	return used, nil
}

func checkLineBudget(key string, got, budget lineBudget) error {
	if err := checkLineKind(key, "production", got.prod, budget.prod); err != nil {
		return err
	}
	return checkLineKind(key, "test", got.test, budget.test)
}

func accountLineFile(root, p string, table, used map[string]lineBudget) error {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return fmt.Errorf("archtest rel: %w", err)
	}
	rel = filepath.ToSlash(rel)
	key := budgetKey(rel, table)
	if key == "" {
		return fmt.Errorf("archtest: Go file %s has no line-budget entry", rel)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return fmt.Errorf("archtest read %s: %w", p, err)
	}
	u := used[key]
	n := strings.Count(string(data), "\n")
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	if strings.HasSuffix(rel, "_test.go") {
		u.test += n
	} else {
		u.prod += n
	}
	used[key] = u
	return nil
}

// budgetKey chooses the most specific declared prefix, so a nested budget
// owns its files instead of also charging them to its parent.
func budgetKey(rel string, table map[string]lineBudget) string {
	best := ""
	for prefix := range table {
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
	return nil
}
