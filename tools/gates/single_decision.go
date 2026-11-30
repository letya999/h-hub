package gates

import (
	"fmt"
	"go/ast"
	"io/fs"
	"strings"
)

var decisionOwners = map[string]string{
	"decideToolRights":          "services/tool-hub/",
	"authorizeSkillFiles":       "services/tool-hub/",
	"authorizeRegistrySkillRun": "services/tool-hub/",
	"CanAct":                    "shared/auth/",
	"DispatchOutbox":            "shared/fsm/",
}

// SingleDecision keeps decisions in their owner and shared APIs at their package boundary.
func SingleDecision(root string) error {
	return walk(root, func(rel string, entry fs.DirEntry) error {
		if entry.IsDir() || !productionGo(rel) {
			return nil
		}
		return checkDecisionSource(root, rel)
	})
}

func checkDecisionSource(root, rel string) error {
	var violation error
	err := inspectSource(root, rel, func(file *ast.File) {
		ast.Inspect(file, func(node ast.Node) bool {
			name := decisionName(node)
			owner := decisionOwners[name]
			if owner == "" || strings.HasPrefix(rel, owner) || callsSharedOwner(node, file, owner) {
				return true
			}
			violation = fmt.Errorf("single-decision: %s belongs in %s, found in %s", name, owner, rel)
			return false
		})
	})
	if err != nil {
		return err
	}
	return violation
}

func decisionName(node ast.Node) string {
	switch n := node.(type) {
	case *ast.FuncDecl:
		return n.Name.Name
	case *ast.CallExpr:
		if id, ok := n.Fun.(*ast.Ident); ok {
			return id.Name
		}
		return selectorName(n.Fun)
	}
	return ""
}

func callsSharedOwner(node ast.Node, file *ast.File, owner string) bool {
	call, ok := node.(*ast.CallExpr)
	if !ok || !strings.HasPrefix(owner, "shared/") {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Obj != nil {
		return false
	}
	return importsDecisionOwner(file, pkg.Name, strings.TrimSuffix(owner, "/"))
}

func importsDecisionOwner(file *ast.File, pkg, owner string) bool {
	for _, imp := range file.Imports {
		importPath := literal(imp.Path)
		if importPath == "github.com/letya999/h-hub/"+owner {
			return pkg == importAlias(imp, importPath)
		}
	}
	return false
}
