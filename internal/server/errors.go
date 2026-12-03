package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

func (s *Server) mapError(operation string, err error, fallback string) error {
	mapped := mapError(err, fallback)
	var statusErr huma.StatusError
	if errors.As(mapped, &statusErr) {
		status := statusErr.GetStatus()
		switch {
		case errors.Is(err, entities.ErrTickerKeyRequired),
			errors.Is(err, entities.ErrInvalidTickerKey),
			errors.Is(err, entities.ErrTickerTypeForbidden),
			errors.Is(err, entities.ErrTickerTopicForbidden),
			errors.Is(err, entities.ErrRateLimited),
			errors.Is(err, entities.ErrInvalidCredentials),
			errors.Is(err, entities.ErrInvalidPairingCode),
			errors.Is(err, entities.ErrInvalidDeviceToken):
			s.logger.Warn(logging.CategorySecurity, "ticker or admin authentication rejected",
				slog.String("operation", operation),
				slog.Int("status", status),
			)
		case status >= http.StatusInternalServerError && !errors.Is(err, entities.ErrServerShuttingDown):
			s.logger.Error(logging.CategoryHTTP, "internal server error",
				slog.String("operation", operation),
				slog.Int("status", status),
				slog.Any("error", err),
			)
		}
	}
	return mapped
}

func mapError(err error, fallback string) error {
	var statusErr huma.StatusError
	if errors.As(err, &statusErr) {
		return err
	}
	switch {
	case errors.Is(err, entities.ErrRateLimited):
		return huma.Error429TooManyRequests(err.Error())
	case errors.Is(err, entities.ErrInvalidCredentials), errors.Is(err, entities.ErrInvalidPairingCode), errors.Is(err, entities.ErrInvalidDeviceToken), errors.Is(err, entities.ErrTickerKeyRequired), errors.Is(err, entities.ErrInvalidTickerKey):
		return huma.Error401Unauthorized(err.Error())
	case errors.Is(err, entities.ErrTickerTypeForbidden), errors.Is(err, entities.ErrTickerTopicForbidden):
		return huma.Error403Forbidden(err.Error())
	case errors.Is(err, entities.ErrNotFound):
		return huma.Error404NotFound("Tick not found")
	case errors.Is(err, entities.ErrInvalidInput):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, entities.ErrConflict), errors.Is(err, entities.ErrSecondFactor), errors.Is(err, entities.ErrFeedCursorFilter):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, entities.ErrServerShuttingDown):
		return huma.Error503ServiceUnavailable(err.Error())
	case errors.Is(err, entities.ErrKeyLookup):
		return huma.Error500InternalServerError(entities.ErrKeyLookup.Error())
	default:
		return huma.Error500InternalServerError(fallback)
	}
}
