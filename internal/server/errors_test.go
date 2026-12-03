package server

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

func TestMapError(t *testing.T) {
	const fallback = "could not do the thing"
	wrapped := func(err error) error { return fmt.Errorf("repository: %w", err) }

	for _, tc := range []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{"rate limited", entities.ErrRateLimited, http.StatusTooManyRequests, entities.ErrRateLimited.Error()},
		{"invalid credentials", entities.ErrInvalidCredentials, http.StatusUnauthorized, entities.ErrInvalidCredentials.Error()},
		{"Ticker Key required", entities.ErrTickerKeyRequired, http.StatusUnauthorized, entities.ErrTickerKeyRequired.Error()},
		{"invalid Ticker Key", entities.ErrInvalidTickerKey, http.StatusUnauthorized, entities.ErrInvalidTickerKey.Error()},
		{"Tick type forbidden", entities.ErrTickerTypeForbidden, http.StatusForbidden, entities.ErrTickerTypeForbidden.Error()},
		// Not-found answers never echo the underlying detail, so another Ticker's IDs are not probed.
		{"not found hides detail", wrapped(entities.ErrNotFound), http.StatusNotFound, "Tick not found"},
		{"invalid input keeps the validation message", entities.InvalidInput("title must be 1 to 200 characters"), http.StatusBadRequest, "title must be 1 to 200 characters"},
		{"conflict", wrapped(entities.ErrConflict), http.StatusConflict, "repository: " + entities.ErrConflict.Error()},
		{"second factor", entities.ErrSecondFactor, http.StatusConflict, entities.ErrSecondFactor.Error()},
		{"feed cursor filter mismatch", entities.ErrFeedCursorFilter, http.StatusConflict, entities.ErrFeedCursorFilter.Error()},
		{"shutting down", entities.ErrServerShuttingDown, http.StatusServiceUnavailable, entities.ErrServerShuttingDown.Error()},
		{"key lookup hides storage detail", fmt.Errorf("%w: %w", entities.ErrKeyLookup, errors.New("SQLITE_BUSY")), http.StatusInternalServerError, entities.ErrKeyLookup.Error()},
		{"unknown error uses the fallback", errors.New("constraint failed: secret detail"), http.StatusInternalServerError, fallback},
		{"wrapped unknown error uses the fallback", fmt.Errorf("wrapped: %w", errors.New("x")), http.StatusInternalServerError, fallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mapError(tc.err, fallback)
			var model *huma.ErrorModel
			if !errors.As(got, &model) {
				t.Fatalf("mapError returned %T, want *huma.ErrorModel", got)
			}
			if model.Status != tc.status || model.Detail != tc.message {
				t.Fatalf("got %d %q, want %d %q", model.Status, model.Detail, tc.status, tc.message)
			}
		})
	}

	t.Run("existing status errors pass through unchanged", func(t *testing.T) {
		original := huma.Error422UnprocessableEntity("validation failed")
		if got := mapError(original, fallback); got != original {
			t.Fatalf("mapError replaced a status error: %v", got)
		}
	})
}
