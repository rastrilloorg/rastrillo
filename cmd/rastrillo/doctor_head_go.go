package main

import (
	"go/ast"
	"go/build"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
)

// goFile is a Go file as parsed, for an edit that must know what the
// line it changes belongs to. One that does not parse holds nothing.
type goFile struct {
	src    string
	files  *token.FileSet
	tree   *ast.File
	broken bool
}

func parseGo(src string) *goFile {
	files := token.NewFileSet()
	tree, err := parser.ParseFile(files, "", src,
		parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		tree = &ast.File{Name: ast.NewIdent("")}
	}
	return &goFile{src: src, files: files, tree: tree, broken: err != nil}
}

func nodesOf[Kind ast.Node](root ast.Node) []Kind {
	var found []Kind
	for node := range ast.Preorder(root) {
		if match, ok := node.(Kind); ok {
			found = append(found, match)
		}
	}
	return found
}

func (file *goFile) offset(pos token.Pos) int {
	return file.files.PositionFor(pos, false).Offset
}

func (file *goFile) line(node ast.Node) int {
	return file.files.PositionFor(node.Pos(), false).Line
}

func (file *goFile) text(node ast.Node) string {
	return file.src[file.offset(node.Pos()):file.offset(node.End())]
}

// importOf is the file's import of a package under its own name, or nil.
func (file *goFile) importOf(imported string) *ast.ImportSpec {
	for _, spec := range file.tree.Imports {
		if name, _ := stringOf(spec.Path); spec.Name == nil &&
			name == imported {
			return spec
		}
	}
	return nil
}

func (file *goFile) importsUI() bool {
	return file.importOf(rastrilloModule+"/ui") != nil
}

// declares reports whether the file declares or imports name at package
// level, or does not parse.
func (file *goFile) declares(name string) bool {
	return file.broken || slices.ContainsFunc(file.tree.Decls,
		func(decl ast.Decl) bool {
			if function, ok := decl.(*ast.FuncDecl); ok {
				return function.Recv == nil && function.Name.Name == name
			}
			general, ok := decl.(*ast.GenDecl)
			return ok && slices.ContainsFunc(general.Specs,
				func(spec ast.Spec) bool { return specDeclares(spec, name) })
		})
}

func specDeclares(spec ast.Spec, name string) bool {
	switch spec := spec.(type) {
	case *ast.TypeSpec:
		return spec.Name.Name == name
	case *ast.ValueSpec:
		return slices.ContainsFunc(spec.Names, func(ident *ast.Ident) bool {
			return ident.Name == name
		})
	case *ast.ImportSpec:
		if spec.Name != nil {
			return spec.Name.Name == name
		}
		imported, _ := stringOf(spec.Path)
		return path.Base(imported) == name
	}
	return false
}

// declaresSite reports whether the file has the app's settings, as the
// package's var site = ui.Site{...}.
func (file *goFile) declaresSite() bool {
	for _, decl := range file.tree.Decls {
		general, ok := decl.(*ast.GenDecl)
		if !ok || general.Tok != token.VAR || !file.importsUI() {
			continue
		}
		for _, spec := range general.Specs {
			value := spec.(*ast.ValueSpec)
			if len(value.Names) != 1 || len(value.Values) != 1 ||
				value.Names[0].Name != "site" {
				continue
			}
			lit, ok := value.Values[0].(*ast.CompositeLit)
			if ok && isUI(lit, "Site") && (value.Type == nil ||
				file.text(value.Type) == "ui.Site") {
				return true
			}
		}
	}
	return false
}

// around is the top-level declaration that holds node.
func (file *goFile) around(node ast.Node) ast.Node {
	for _, decl := range file.tree.Decls {
		if decl.Pos() <= node.Pos() && node.Pos() < decl.End() {
			return decl
		}
	}
	return file.tree
}

// usesNear reports whether name is an identifier in the declaration that
// holds node, where an edit that reads or declares one would clash.
func (file *goFile) usesNear(node ast.Node, name string) bool {
	return slices.ContainsFunc(nodesOf[*ast.Ident](file.around(node)),
		func(ident *ast.Ident) bool { return ident.Name == name })
}

// mentions reports whether that declaration has the string text, such as
// the key of a value it already sets.
func (file *goFile) mentions(node ast.Node, text string) bool {
	return slices.ContainsFunc(nodesOf[*ast.BasicLit](file.around(node)),
		func(lit *ast.BasicLit) bool {
			value, _ := stringOf(lit)
			return value == text
		})
}

// rebinds reports whether that declaration gives name a meaning of its
// own, as a parameter or a local variable does.
func (file *goFile) rebinds(node ast.Node, name string) bool {
	var bound []ast.Expr
	for inner := range ast.Preorder(file.around(node)) {
		switch inner := inner.(type) {
		case *ast.AssignStmt:
			bound = append(bound, inner.Lhs...)
		case *ast.RangeStmt:
			bound = append(bound, inner.Key, inner.Value)
		case *ast.Field:
			for _, ident := range inner.Names {
				bound = append(bound, ident)
			}
		case *ast.ValueSpec:
			for _, ident := range inner.Names {
				bound = append(bound, ident)
			}
		}
	}
	return slices.ContainsFunc(bound, func(target ast.Expr) bool {
		ident, ok := target.(*ast.Ident)
		return ok && ident.Name == name
	})
}

// embeds reports whether the file's variable is an embed.FS that holds
// the file called name.
func (file *goFile) embeds(variable, name string) bool {
	for _, decl := range file.tree.Decls {
		general, ok := decl.(*ast.GenDecl)
		if !ok || general.Tok != token.VAR || file.importOf("embed") == nil {
			continue
		}
		for _, spec := range general.Specs {
			value := spec.(*ast.ValueSpec)
			if value.Names[0].Name != variable || value.Type == nil ||
				file.text(value.Type) != "embed.FS" {
				continue
			}
			return embedCovers(general.Doc, name) ||
				embedCovers(value.Doc, name)
		}
	}
	return false
}

func embedCovers(doc *ast.CommentGroup, name string) bool {
	if doc == nil {
		return false
	}
	for _, comment := range doc.List {
		patterns, ok := strings.CutPrefix(comment.Text, "//go:embed ")
		if !ok {
			continue
		}
		for _, pattern := range strings.Fields(patterns) {
			pattern = strings.TrimPrefix(pattern, "all:")
			matched, _ := path.Match(pattern, name)
			if matched || strings.HasPrefix(name, pattern+"/") {
				return true
			}
		}
	}
	return false
}

// constrained reports whether the file, called name, is only in some
// builds: by a build line, or by a platform in its name.
func (file *goFile) constrained(name string) bool {
	for _, line := range strings.Split(file.src, "\n") {
		if strings.HasPrefix(line, "//go:build ") ||
			strings.HasPrefix(line, "// +build ") {
			return true
		}
	}
	nowhere := build.Context{GOOS: "none", GOARCH: "none", CgoEnabled: true,
		OpenFile: func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(file.src)), nil
		}}
	matched, err := nowhere.MatchFile("", name)
	return err != nil || !matched
}

// pagesConfigs are the configs the file hands straight to ui.NewPages.
func (file *goFile) pagesConfigs() []*ast.CompositeLit {
	var found []*ast.CompositeLit
	if !file.importsUI() {
		return nil
	}
	for _, call := range nodesOf[*ast.CallExpr](file.tree) {
		if len(call.Args) != 1 || file.text(call.Fun) != "ui.NewPages" ||
			file.rebinds(call, "ui") {
			continue
		}
		lit, ok := call.Args[0].(*ast.CompositeLit)
		if ok && isUI(lit, "PagesConfig") {
			found = append(found, lit)
		}
	}
	return found
}

// statement finds the statements that start with the wanted lines, all
// directly in body and in that order, and returns the last, or nil.
func (file *goFile) statement(
	body *ast.BlockStmt, wanted ...string,
) ast.Node {
	if body == nil {
		return nil
	}
	for _, statement := range body.List {
		if !strings.HasPrefix(file.text(statement)+"\n", wanted[0]+"\n") {
			continue
		}
		if wanted = wanted[1:]; len(wanted) == 0 {
			return statement
		}
	}
	return nil
}

// statementOf is statement for the function the scaffold called name,
// unless ui in it is something other than the package.
func (file *goFile) statementOf(name string, wanted ...string) ast.Node {
	for _, function := range nodesOf[*ast.FuncDecl](file.tree) {
		if function.Name.Name == name && !file.rebinds(function, "ui") {
			return file.statement(function.Body, wanted...)
		}
	}
	return nil
}

// swapAt replaces the whole lines old, which the file must hold once,
// around the start of node. It reports false when node is nil or
// elsewhere: the lines are then some other code's.
func (file *goFile) swapAt(node ast.Node, old, with string) (string, bool) {
	before, after, found := strings.Cut("\n"+file.src, "\n"+old+"\n")
	if !found || node == nil ||
		strings.Contains("\n"+after, "\n"+old+"\n") {
		return file.src, false
	}
	start := len(before)
	offset := file.offset(node.Pos())
	if offset < start || offset >= start+len(old) {
		return file.src, false
	}
	return file.src[:start] + with + file.src[start+len(old):], true
}

// stringOf is the value of a string literal, however it is quoted.
func stringOf(value ast.Expr) (string, bool) {
	lit, ok := value.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

// stillClean is edited when gofmt leaves both it and src alone, and
// otherwise src: nothing but the edit may move in a person's file.
func stillClean(src, edited string) (string, bool) {
	for _, source := range []string{src, edited} {
		clean, err := format.Source([]byte(source))
		if err != nil || string(clean) != source {
			return src, false
		}
	}
	return edited, edited != src
}
