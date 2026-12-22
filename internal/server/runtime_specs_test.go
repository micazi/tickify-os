package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/micazi/tickify-os/internal/data/realtime"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

// The first requests for the API description and docs may arrive together, from
// different runtimes. The race detector reports unsynchronised caching here.
func TestFirstSpecRequestsFromTwoRuntimesDoNotRace(t *testing.T) {
	s := routerWithoutRuntime(t, false)
	var handlers []http.Handler
	for range 2 {
		hub := realtime.NewHub()
		t.Cleanup(hub.Close)
		handler, err := s.Bind(Runtime{UseCases: usecases.New(newFakeStore()), Hub: hub})
		if err != nil {
			t.Fatal(err)
		}
		handlers = append(handlers, handler)
	}
	paths := []string{"/openapi.json", "/openapi.yaml", "/openapi-3.0.json", "/openapi-3.0.yaml", "/docs", "/schemas/TickResponse.json"}

	start := make(chan struct{})
	var wg sync.WaitGroup
	bodies := make([][2][]byte, len(paths))
	for p, path := range paths {
		for h, handler := range handlers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
				if w.Code != http.StatusOK || w.Body.Len() == 0 {
					t.Errorf("%s: status=%d length=%d", path, w.Code, w.Body.Len())
				}
				bodies[p][h] = w.Body.Bytes()
			}()
		}
	}
	close(start)
	wg.Wait()
	for p, path := range paths {
		if !bytes.Equal(bodies[p][0], bodies[p][1]) {
			t.Errorf("%s differs between runtimes", path)
		}
	}
}
