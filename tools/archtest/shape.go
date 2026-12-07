package archtest

import (
	"fmt"
	"go/ast"
	"path"
	"strconv"
	"strings"
)

const modulePath = "github.com/letya999/h-hub/"

type typeInfo struct {
	fields, methods, pointers, values int
	structure, sameType               bool
	embedded                          []string
	alias                             string
	aliasDepth                        int
}

type typesByName map[string]*typeInfo

func (types typesByName) get(name string) *typeInfo {
	if types[name] == nil {
		types[name] = &typeInfo{}
	}
	return types[name]
}

func (types typesByName) collect(dir string, imports map[string]string, file *ast.File) {
	for _, declaration := range file.Decls {
		switch node := declaration.(type) {
		case *ast.FuncDecl:
			types.addOperation(dir, node)
		case *ast.GenDecl:
			types.addFields(dir, imports, node)
		}
	}
}

func (types typesByName) addOperation(dir string, fn *ast.FuncDecl) {
	if fn.Recv.NumFields() != 0 {
		if name := typeName(dir, nil, fn.Recv.List[0].Type); name != "" {
			types.get(name).methods++
		}
		return
	}
	if fn.Type.Params.NumFields() == 0 {
		return
	}
	expr := fn.Type.Params.List[0].Type
	name := typeName(dir, nil, expr)
	if name == "" {
		return
	}
	switch pointerDepth(expr) {
	case 0:
		types.get(name).values++
	case 1:
		types.get(name).pointers++
	}
}

func (types typesByName) addFields(dir string, imports map[string]string, decl *ast.GenDecl) {
	for _, spec := range decl.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok {
			continue
		}
		t := types.get(path.Join(dir, ts.Name.Name))
		if structType, ok := ts.Type.(*ast.StructType); ok {
			t.structure = true
			for _, field := range structType.Fields.List {
				if len(field.Names) == 0 {
					t.embedded = append(t.embedded, typeName(dir, imports, field.Type))
					continue
				}
				t.fields += len(field.Names)
			}
		} else {
			t.alias = typeName(dir, imports, ts.Type)
			t.sameType = ts.Assign.IsValid()
			t.aliasDepth = pointerDepth(ts.Type)
		}
	}
}

func localImports(file *ast.File, names map[string]string) map[string]string {
	imports := map[string]string{}
	for _, imp := range file.Imports {
		quoted := imp.Path.Value
		pkg, err := strconv.Unquote(quoted)
		if err != nil || !strings.HasPrefix(pkg, modulePath) {
			continue
		}
		dir := strings.TrimPrefix(pkg, modulePath)
		name := names[dir]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		imports[name] = dir
	}
	return imports
}

func typeName(dir string, imports map[string]string, expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return path.Join(dir, expr.Name)
	case *ast.StarExpr:
		return typeName(dir, imports, expr.X)
	case *ast.IndexExpr:
		return typeName(dir, imports, expr.X)
	case *ast.IndexListExpr:
		return typeName(dir, imports, expr.X)
	case *ast.SelectorExpr:
		if pkg, ok := expr.X.(*ast.Ident); ok && imports[pkg.Name] != "" {
			return path.Join(imports[pkg.Name], expr.Sel.Name)
		}
	}
	return ""
}

func pointerDepth(expr ast.Expr) int {
	if ptr, ok := expr.(*ast.StarExpr); ok {
		return 1 + pointerDepth(ptr.X)
	}
	return 0
}

func (types typesByName) operationCounts() map[string]int {
	totals := map[string]int{}
	for name, t := range types {
		canonical, depth := types.canonicalName(name)
		totals[canonical] += t.methods
		if typ := types[canonical]; !typ.structure && typ.alias == "" {
			continue
		}
		switch depth {
		case 0:
			totals[canonical] += t.pointers
		case 1:
			totals[canonical] += t.values
		}
	}
	return totals
}

func (types typesByName) canonicalName(name string) (string, int) {
	depth := 0
	for range len(types) {
		t := types[name]
		if !t.sameType || types[t.alias] == nil {
			break
		}
		name = t.alias
		depth += t.aliasDepth
	}
	return name, depth
}

func (types typesByName) expandedFields(name string, ancestors map[string]bool) int {
	t := types[name]
	if t == nil || ancestors[name] {
		return 0
	}
	ancestors[name] = true
	defer delete(ancestors, name)
	count := t.fields + types.expandedFields(t.alias, ancestors)
	for _, embedded := range t.embedded {
		count += max(1, types.expandedFields(embedded, ancestors))
	}
	return count
}

type shapeLimit struct{ methods, fields int }

// Transitional ceilings are measured per type. The default stays at 20.
var shapeLimits = map[string]shapeLimit{
	"contracts/toolhub/v1/Recipe":                              {methods: 26},
	"test/e2e/channel/workspaceProof":                          {methods: 53},
	"contracts/egress/v1/ConnectorAccess":                      {fields: 21},
	"services/credential-broker/internal/svc/connectorForm":    {methods: 24, fields: 22},
	"services/credential-broker/internal/svc/connectorFormOps": {methods: 39},
	"services/harness-runtime/internal/svc/Server":             {methods: 26},
	"services/memory-hub/internal/svc/proposal":                {fields: 22},
	"services/memory-hub/internal/svc/vaultStorage":            {methods: 21},
	"services/spawn-controller/internal/backend/Docker":        {methods: 25},
	"services/spawn-controller/internal/svc/Server":            {methods: 84},
	"services/tool-hub/internal/ownerreq/Server":               {methods: 24},
	"services/tool-hub/internal/svc/Server":                    {methods: 79},
	"test/e2e/channel/publicBrowserSnapshot":                   {fields: 21},
}

func (types typesByName) check(name string, methods int, limit shapeLimit) error {
	fields := types.expandedFields(name, map[string]bool{})
	if ceiling := max(maxMethods, limit.methods); methods > ceiling {
		return fmt.Errorf("archtest: type %s has %d operations, max %d", name, methods, ceiling)
	}
	if ceiling := max(maxFields, limit.fields); fields > ceiling {
		return fmt.Errorf("archtest: type %s has %d fields, max %d", name, fields, ceiling)
	}
	return nil
}
