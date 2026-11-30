package gates

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

var operationName = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)

func productionGo(path string) bool {
	return strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go")
}

func inventoryContract(root, rel, contract string, ownership ownershipMap, expected map[ownedItem]string) error {
	item := ownedItem{"contract", contract}
	owner := ownership.owners[item]
	expected[item] = ""
	if owner == "" {
		return fmt.Errorf("ownership: no owner for contract %s", contract)
	}
	return inspectSource(root, rel, func(file *ast.File) {
		ast.Inspect(file, func(node ast.Node) bool {
			for _, op := range declaredOperations(node) {
				expected[ownedItem{"operation", contract + "." + op}] = owner
			}
			return true
		})
	})
}

func inspectSource(root, rel string, visit func(*ast.File)) error {
	file, err := parser.ParseFile(token.NewFileSet(), root+"/"+rel, nil, 0)
	if err != nil {
		return fmt.Errorf("parse %s: %w", rel, err)
	}
	visit(file)
	return nil
}

func declaredOperations(node ast.Node) []string {
	var ops []string
	switch n := node.(type) {
	case *ast.CompositeLit:
		typ, ok := n.Type.(*ast.MapType)
		if !ok || selectorName(typ.Value) != "Handler" {
			return nil
		}
		for _, elt := range n.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				ops = appendOperation(ops, literal(kv.Key))
			}
		}
	case *ast.ValueSpec:
		return pathOperations(n)
	default:
		ops = appendOperation(ops, clientOperation(node))
	}
	return ops
}

func pathOperations(n *ast.ValueSpec) []string {
	var ops []string
	for i, value := range n.Values {
		path := literal(value)
		if strings.HasSuffix(n.Names[i].Name, "Path") && strings.HasPrefix(path, "/") {
			ops = append(ops, path)
		}
	}
	return ops
}

func appendOperation(ops []string, name string) []string {
	if operationName.MatchString(name) {
		return append(ops, name)
	}
	return ops
}

func clientOperation(node ast.Node) string {
	switch n := node.(type) {
	case *ast.CallExpr:
		if name, ok := n.Fun.(*ast.Ident); ok && name.Name == "call" && len(n.Args) > 2 {
			return literal(n.Args[2])
		}
		name := selectorName(n.Fun)
		if (name == "Call" || name == "call") && len(n.Args) > 1 {
			return literal(n.Args[1])
		}
	case *ast.KeyValueExpr:
		if key, ok := n.Key.(*ast.Ident); ok && key.Name == "Path" {
			path, _ := strings.CutPrefix(literal(n.Value), "/v1/")
			return path
		}
	}
	return ""
}

func literal(expr ast.Expr) string {
	if s, ok := expr.(*ast.BasicLit); ok && s.Kind == token.STRING {
		value, err := strconv.Unquote(s.Value)
		if err == nil {
			return value
		}
	}
	return ""
}

func selectorName(expr ast.Expr) string {
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		return sel.Sel.Name
	}
	return ""
}
