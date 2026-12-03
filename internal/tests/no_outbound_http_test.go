package tests_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestNoOutboundNetworkClients guards DEC-005 (no outgoing webhooks) and BR-002 (Tick URLs are
// never fetched by the server): production Go code must not construct outbound HTTP or raw
// network clients. Serving HTTP (handlers, servers, listeners) remains allowed.
//
// Scope: standard-library client APIs only. Third-party HTTP client modules cannot be detected
// here; CONVENTIONS.md §9 already requires explicit approval for every new Go module.
func TestNoOutboundNetworkClients(t *testing.T) {
	forbidden := map[string]map[string]bool{
		"net/http": {
			"Get": true, "Head": true, "Post": true, "PostForm": true, "NewRequest": true, "NewRequestWithContext": true,
			"Client": true, "DefaultClient": true, "Transport": true, "DefaultTransport": true, "RoundTripper": true,
		},
		"net":               {"Dial": true, "DialTimeout": true, "DialTCP": true, "DialUDP": true, "DialIP": true, "DialUnix": true, "Dialer": true},
		"crypto/tls":        {"Dial": true, "DialWithDialer": true, "Dialer": true},
		"net/http/httputil": {"ReverseProxy": true, "NewSingleHostReverseProxy": true},
		"net/smtp":          nil, // any use is forbidden
		"net/rpc":           nil,
		"net/rpc/jsonrpc":   nil,
	}

	fset := token.NewFileSet()
	root := moduleRoot(t)
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (d.Name() == "web" && filepath.Dir(path) == root || d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		checked++
		aliases := map[string]string{}
		for _, spec := range file.Imports {
			importPath, _ := strconv.Unquote(spec.Path.Value)
			names, watched := forbidden[importPath]
			if !watched {
				continue
			}
			if names == nil {
				t.Errorf("%s imports %s", fset.Position(spec.Pos()), importPath)
				continue
			}
			name := importPath[strings.LastIndex(importPath, "/")+1:]
			if spec.Name != nil {
				name = spec.Name.Name
			}
			if name == "." || name == "_" {
				t.Errorf("%s uses a %q import of %s; the guard cannot check it", fset.Position(spec.Pos()), name, importPath)
				continue
			}
			aliases[name] = importPath
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if importPath, ok := aliases[pkg.Name]; ok && forbidden[importPath][sel.Sel.Name] {
				t.Errorf("%s uses outbound client %s.%s (DEC-005)", fset.Position(sel.Pos()), importPath, sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 20 {
		t.Fatalf("checked only %d production files; the walk is not covering the module", checked)
	}
}
