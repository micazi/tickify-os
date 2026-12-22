package app

import (
	"testing"
	"testing/fstest"

	"github.com/micazi/tickify-os/internal/server"
)

// prebuiltServer builds a server and returns a function that opens apps with it
// as Config.Server, plus the server's route list.
func prebuiltServer(t *testing.T) (open func(Config) (*App, error), routes []string) {
	t.Helper()
	files := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>dashboard page</title>")},
		"assets/app.js":        {Data: []byte("asset file")},
		"favicon-32-light.png": {Data: []byte("light icon")},
		"favicon-32-dark.png":  {Data: []byte("dark icon")},
		"apple-touch-icon.png": {Data: []byte("touch icon")},
		"logo.webp":            {Data: []byte("default light logo")},
		"logo-dark.webp":       {Data: []byte("default dark logo")},
	}
	srv, err := server.New(server.Config{DashboardFS: files, LogoFS: files})
	if err != nil {
		t.Fatalf("server.New without use cases: %v", err)
	}
	return func(cfg Config) (*App, error) {
		cfg.Server = srv
		return New(cfg)
	}, srv.Routes()
}
