package tests_test

import (
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func moduleRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve module root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("expected module root with go.mod at %s: %v", root, err)
	}
	return root
}

func TestCorePackageBoundaries(t *testing.T) {
	const module = "github.com/micazi/tickify-os"
	root := moduleRoot(t)
	for _, check := range []struct {
		dir     string
		allowed []string
		noStd   []string
	}{
		{
			dir:     "internal/core/config",
			allowed: nil,
			noStd:   []string{"database", "net/http"},
		},
		{
			dir:     "internal/core/logging",
			allowed: nil,
			noStd:   []string{"database", "net/http"},
		},
		{
			dir:     "internal/domain/entities",
			allowed: nil,
			noStd:   []string{"database", "net/http"},
		},
		{
			dir:     "internal/domain/ports",
			allowed: []string{module + "/internal/domain/entities"},
			noStd:   []string{"database", "net/http"},
		},
		{
			dir: "internal/domain/usecases",
			allowed: []string{
				module + "/internal/domain/entities",
				module + "/internal/domain/ports",
				"golang.org/x/crypto/argon2",
				"golang.org/x/crypto/chacha20poly1305",
				"golang.org/x/image/webp",
			},
			noStd: []string{"database", "net/http"},
		},
		{
			dir: "internal/data/sqlite",
			allowed: []string{
				module + "/internal/core/logging",
				module + "/internal/domain/entities",
				module + "/internal/domain/ports",
				"modernc.org/sqlite",
			},
			noStd: []string{"net/http"},
		},
		{
			dir:     "internal/data/pushrelay",
			allowed: []string{module + "/internal/domain/entities", module + "/internal/domain/ports"},
			noStd:   []string{"database"},
		},
		{
			dir:     "internal/data/realtime",
			allowed: []string{module + "/internal/domain/entities", module + "/internal/domain/ports"},
			noStd:   []string{"database", "net/http"},
		},
		{
			dir: "internal/server",
			allowed: []string{
				module + "/internal/core/config",
				module + "/internal/core/logging",
				module + "/internal/domain/entities",
				module + "/internal/domain/ports",
				module + "/internal/domain/usecases",
				module + "/internal/data/realtime",
				"github.com/danielgtaylor/huma/v2",
				"github.com/danielgtaylor/huma/v2/adapters/humago",
			},
			noStd: []string{"database"},
		},
		{
			dir: "internal/app",
			allowed: []string{
				module + "/internal/core/config",
				module + "/internal/core/logging",
				module + "/internal/data/sqlite",
				module + "/internal/data/realtime",
				module + "/internal/data/pushrelay",
				module + "/internal/domain/usecases",
				module + "/internal/server",
				module + "/internal/server/web",
			},
			noStd: []string{"database"},
		},
	} {
		t.Run(check.dir, func(t *testing.T) {
			pkg, err := build.Default.ImportDir(filepath.Join(root, check.dir), 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range pkg.Imports {
				for _, denied := range check.noStd {
					if path == denied || strings.HasPrefix(path, denied+"/") {
						t.Fatalf("%s must not depend on %s", check.dir, path)
					}
				}
				first, _, _ := strings.Cut(path, "/")
				if !strings.Contains(first, ".") {
					continue // Standard library.
				}
				allowed := false
				for _, want := range check.allowed {
					allowed = allowed || path == want
				}
				if !allowed {
					t.Fatalf("%s must not depend on %s", check.dir, path)
				}
			}
		})
	}
}

func TestNoStdlibUnstructuredLog(t *testing.T) {
	fset := token.NewFileSet()
	root := moduleRoot(t)
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range file.Imports {
				if imp.Path.Value == `"log"` {
					display := path
					if rel, relErr := filepath.Rel(root, path); relErr == nil {
						display = rel
					}
					t.Errorf("%s imports stdlib \"log\"; use internal/core/logging instead", display)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
