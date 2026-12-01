package gates

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

// DeadEdge requires each declared caller and callee pair to have a production use.
func DeadEdge(root string) error {
	f, err := readDeployment(root)
	if err != nil {
		return err
	}
	ownership, err := readOwnership(root)
	if err != nil {
		return err
	}
	calls, err := productionCalls(root, ownership)
	if err != nil {
		return err
	}
	type pair struct{ from, to string }
	edges := map[pair]bool{}
	for _, edge := range f.EdgePairs() {
		key := pair{edge.From, edge.To}
		edges[key] = edges[key] || calls[edge.From][edge.To+"."+edge.Op]
	}
	var missing []error
	for edge, live := range edges {
		if !live {
			missing = append(missing, fmt.Errorf("dead-edge: %s -> %s has no production call", edge.from, edge.to))
		}
	}
	return errors.Join(missing...)
}

func productionCalls(root string, ownership ownershipMap) (map[string]map[string]bool, error) {
	aliases, err := wireAliases(root)
	if err != nil {
		return nil, err
	}
	calls := map[string]map[string]bool{}
	err = walk(root, func(rel string, entry fs.DirEntry) error {
		path := strings.Split(rel, "/")
		if entry.IsDir() || len(path) < 3 || !productionGo(rel) {
			return nil
		}
		var caller string
		switch {
		case path[0] == "services":
			caller = path[1]
		case path[0] == "cmd" && path[1] == "hubctl":
			caller = "operator"
		default:
			return nil
		}
		if calls[caller] == nil {
			calls[caller] = map[string]bool{}
		}
		return inspectSource(root, rel, func(file *ast.File) {
			recordCalls(file, ownership, aliases, calls[caller])
		})
	})
	return calls, err
}

func wireAliases(root string) (map[ownedItem]string, error) {
	out := map[ownedItem]string{}
	err := walk(root, func(rel string, entry fs.DirEntry) error {
		contract := contractFile(rel)
		if entry.IsDir() || contract == "" {
			return nil
		}
		return inspectSource(root, rel, func(file *ast.File) {
			recordAliases(file, contract, out)
		})
	})
	return out, err
}

var contractSource = regexp.MustCompile(`^contracts/([^/]+)/v1/[^/]+\.go$`)

func contractFile(rel string) string {
	if m := contractSource.FindStringSubmatch(rel); m != nil && productionGo(rel) {
		return m[1]
	}
	return ""
}

func recordAliases(file *ast.File, contract string, out map[ownedItem]string) {
	for _, decl := range file.Decls {
		f, ok := decl.(*ast.FuncDecl)
		if !ok || !f.Name.IsExported() || f.Body == nil {
			continue
		}
		ast.Inspect(f.Body, func(node ast.Node) bool {
			if op := clientOperation(node); operationName.MatchString(op) {
				out[ownedItem{contract, f.Name.Name}] = op
			}
			return true
		})
	}
}

func contractImports(file *ast.File) map[string]string {
	contracts := map[string]string{}
	for _, imp := range file.Imports {
		importPath := literal(imp.Path)
		_, tail, _ := strings.Cut(importPath, "/contracts/")
		contract, version, _ := strings.Cut(tail, "/")
		if version == "v1" {
			contracts[importAlias(imp, importPath)] = contract
		}
	}
	return contracts
}

func importAlias(imp *ast.ImportSpec, importPath string) string {
	if imp.Name != nil {
		return imp.Name.Name
	}
	return path.Base(importPath)
}

func recordCalls(file *ast.File, ownership ownershipMap, aliases map[ownedItem]string, calls map[string]bool) {
	contracts := contractImports(file)
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		contract := contractForCall(call, contracts)
		op := aliases[ownedItem{contract, selectorName(call.Fun)}]
		if owner := ownership.owners[ownedItem{"operation", contract + "." + op}]; owner != "" {
			calls[owner+"."+op] = true
		}
		return true
	})
}

func contractForCall(call *ast.CallExpr, imports map[string]string) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if id, ok := sel.X.(*ast.Ident); ok && id.Obj == nil && imports[id.Name] != "" {
		return imports[id.Name]
	}
	if typ := expressionType(sel.X); typ != nil {
		return imports[packageOfType(typ)]
	}
	// shortcut: wrapper calls use the typed request to witness the contract.
	// Resolve cross-file receiver types if the request has no local type.
	for _, arg := range call.Args {
		if contract := imports[packageOfType(expressionType(arg))]; contract != "" {
			return contract
		}
	}
	return ""
}

func expressionType(expr ast.Expr) ast.Expr {
	switch expr := expr.(type) {
	case *ast.CompositeLit:
		return expr.Type
	case *ast.UnaryExpr:
		return expressionType(expr.X)
	case *ast.Ident:
		return localType(expr)
	case *ast.CallExpr:
		return functionResult(expr.Fun)
	}
	return nil
}

func functionResult(fun ast.Expr) ast.Expr {
	id, ok := fun.(*ast.Ident)
	if !ok || id.Obj == nil {
		return nil
	}
	decl, ok := id.Obj.Decl.(*ast.FuncDecl)
	if !ok || decl.Type.Results == nil {
		return nil
	}
	return decl.Type.Results.List[0].Type
}

func localType(id *ast.Ident) ast.Expr {
	if id.Obj == nil {
		return nil
	}
	switch d := id.Obj.Decl.(type) {
	case *ast.Field:
		return d.Type
	case *ast.ValueSpec:
		return d.Type
	case *ast.AssignStmt:
		return assignmentType(id.Obj.Pos(), d)
	}
	return nil
}

func assignmentType(pos token.Pos, assignment *ast.AssignStmt) ast.Expr {
	if len(assignment.Rhs) == 1 {
		return expressionType(assignment.Rhs[0])
	}
	for i, rhs := range assignment.Rhs {
		if i < len(assignment.Lhs) && assignment.Lhs[i].Pos() == pos {
			return expressionType(rhs)
		}
	}
	return nil
}

func packageOfType(expr ast.Expr) string {
	switch typ := expr.(type) {
	case *ast.StarExpr:
		return packageOfType(typ.X)
	case *ast.SelectorExpr:
		if pkg, ok := typ.X.(*ast.Ident); ok {
			return pkg.Name
		}
	}
	return ""
}
