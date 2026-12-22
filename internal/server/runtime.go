package server

import (
	"context"
	"fmt"
	"net/http"

	"github.com/micazi/tickify-os/internal/data/realtime"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

// Runtime is the state a request is served with: the use cases, the live hub and
// the title of one instance.
type Runtime struct {
	UseCases    *usecases.Bundle
	Hub         *realtime.Hub
	ServerTitle string
}

type runtimeKey struct{}

// runtimeFrom returns the runtime of a request. requireRuntime guarantees it
// exists for every route.
func runtimeFrom(ctx context.Context) *Runtime {
	rt, _ := ctx.Value(runtimeKey{}).(*Runtime)
	return rt
}

func useCases(ctx context.Context) *usecases.Bundle { return runtimeFrom(ctx).UseCases }

// Bind returns a handler that serves the routes with rt.
func (s *Server) Bind(rt Runtime) (http.Handler, error) {
	if rt.UseCases == nil || rt.Hub == nil {
		return nil, fmt.Errorf("UseCases and Hub are required")
	}
	next := s.unbound()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), runtimeKey{}, &rt)))
	}), nil
}

// unbound is the compiled routes with no runtime attached to the request.
func (s *Server) unbound() http.Handler { return s.handler }

func requireRuntime(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if runtimeFrom(r.Context()) == nil {
			http.Error(w, "server unavailable", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}
