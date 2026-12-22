package app

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/micazi/tickify-os/internal/core/config"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite the published API description fixtures")

// publishedDocuments is every response that describes the public API.
func publishedDocuments(t *testing.T, s *Server) map[string][]byte {
	t.Helper()
	get := func(path string) []byte {
		t.Helper()
		w := request(t, s, http.MethodGet, path, nil, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s status=%d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	out := map[string][]byte{}
	for _, path := range []string{"/openapi.json", "/openapi.yaml", "/openapi-3.0.json", "/openapi-3.0.yaml", "/docs"} {
		out[strings.ReplaceAll(strings.TrimPrefix(path, "/"), "/", "_")] = get(path)
	}
	var spec struct {
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(out["openapi.json"], &spec); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(spec.Components.Schemas))
	for name := range spec.Components.Schemas {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out["schema_"+name+".json"] = get("/schemas/" + name + ".json")
	}
	return out
}

// useFixtureVersion pins the build version that appears in the descriptions, so
// the comparison does not depend on how the test binary was linked.
func useFixtureVersion(t *testing.T) {
	t.Helper()
	previous := config.AppVersion
	config.AppVersion = "dev"
	t.Cleanup(func() { config.AppVersion = previous })
}

func compareWithGolden(t *testing.T, got map[string][]byte) {
	t.Helper()
	dir := filepath.Join("testdata", "openapi")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(got) {
		t.Errorf("published documents=%d, fixtures=%d", len(got), len(entries))
	}
	for name, body := range got {
		want, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("no fixture for %s: %v", name, err)
			continue
		}
		if !bytes.Equal(body, want) {
			t.Errorf("%s differs from the fixture (%d bytes, want %d)", name, len(body), len(want))
		}
	}
}

// The public API description is byte-identical to the baseline.
func TestPublishedAPIDescriptionIsUnchanged(t *testing.T) {
	useFixtureVersion(t)
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	got := publishedDocuments(t, s)
	if *updateGolden {
		for name, body := range got {
			if err := os.WriteFile(filepath.Join("testdata", "openapi", name), body, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	compareWithGolden(t, got)
}
