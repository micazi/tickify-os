package tests_test

import (
	"bytes"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// loadServerPackage type-checks the non-test files of internal/server against
// the compiler's export data.
func loadServerPackage(t *testing.T) (*types.Package, []*ast.File, *types.Info) {
	t.Helper()
	root := moduleRoot(t)
	list := exec.Command("go", "list", "-buildvcs=false", "-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}", "./internal/server")
	list.Dir = root
	var stderr bytes.Buffer
	list.Stderr = &stderr
	out, err := list.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, &stderr)
	}
	exports := map[string]string{}
	for line := range strings.SplitSeq(string(out), "\n") {
		if path, file, ok := strings.Cut(line, "\t"); ok {
			exports[path] = file
		}
	}
	fset := token.NewFileSet()
	names, err := filepath.Glob(filepath.Join(root, "internal", "server", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})}
	pkg, err := conf.Check("github.com/micazi/tickify-os/internal/server", fset, files, info)
	if err != nil {
		t.Fatal(err)
	}
	return pkg, files, info
}

// reachesRuntime reports the first runtime type that typ can hold.
func reachesRuntime(typ types.Type, own *types.Package, seen map[types.Type]bool) string {
	if typ == nil || seen[typ] {
		return ""
	}
	seen[typ] = true
	next := func(t types.Type) string { return reachesRuntime(t, own, seen) }
	switch t := typ.(type) {
	case *types.Alias:
		return next(types.Unalias(t))
	case *types.Named:
		if pkg := t.Obj().Pkg(); pkg != nil {
			if strings.HasSuffix(pkg.Path(), "/internal/domain/usecases") || strings.HasSuffix(pkg.Path(), "/internal/data/realtime") {
				return t.String()
			}
		}
		for i := range t.TypeArgs().Len() {
			if found := next(t.TypeArgs().At(i)); found != "" {
				return found
			}
		}
		if t.Obj().Pkg() == own {
			return next(t.Underlying())
		}
	case *types.Pointer:
		return next(t.Elem())
	case *types.Slice:
		return next(t.Elem())
	case *types.Array:
		return next(t.Elem())
	case *types.Chan:
		return next(t.Elem())
	case *types.Map:
		if found := next(t.Key()); found != "" {
			return found
		}
		return next(t.Elem())
	case *types.Struct:
		for i := range t.NumFields() {
			if found := next(t.Field(i).Type()); found != "" {
				return found
			}
		}
	case *types.Signature:
		for _, tuple := range []*types.Tuple{t.Params(), t.Results()} {
			for i := range tuple.Len() {
				if found := next(tuple.At(i).Type()); found != "" {
					return found
				}
			}
		}
	}
	return ""
}

// The server holds presentation settings only. Use cases and the hub come
// with each request.
func TestServerHoldsNoRuntime(t *testing.T) {
	pkg, _, _ := loadServerPackage(t)
	for _, name := range pkg.Scope().Names() {
		object := pkg.Scope().Lookup(name)
		var typ types.Type
		switch object.(type) {
		case *types.Var:
			typ = object.Type()
		case *types.TypeName:
			if name != "Server" && name != "Config" {
				continue
			}
			typ = object.Type()
		default:
			continue
		}
		if found := reachesRuntime(typ, pkg, map[types.Type]bool{}); found != "" {
			t.Errorf("server.%s holds %s", name, found)
		}
	}
	for _, name := range []string{"Server", "Config"} {
		if pkg.Scope().Lookup(name) == nil {
			t.Errorf("server.%s is missing", name)
		}
	}
}

// Every route goes through the one recording mux.
func TestServerBuildsExactlyOneMux(t *testing.T) {
	_, files, info := loadServerPackage(t)
	created := 0
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.Ident:
				object := info.Uses[n]
				if object == nil || object.Pkg() == nil || object.Pkg().Path() != "net/http" {
					return true
				}
				switch object.Name() {
				case "NewServeMux":
					created++
				case "DefaultServeMux":
					t.Errorf("internal/server uses http.DefaultServeMux")
				}
			case *ast.CompositeLit:
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "ServeMux" {
					t.Errorf("internal/server builds a ServeMux literal")
				}
			}
			return true
		})
	}
	if created != 1 {
		t.Errorf("http.NewServeMux is used %d times in internal/server, want 1", created)
	}
}
