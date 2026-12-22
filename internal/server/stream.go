package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

func (s *Server) streamHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rt := runtimeFrom(r.Context())
		var (
			validate      func() bool
			invalidReason string
		)
		if authHeader := r.Header.Get("Authorization"); authHeader != "" {
			if _, err := s.requireDeviceAuth(r.Context(), authHeader); err != nil {
				http.Error(w, entities.ErrInvalidDeviceToken.Error(), http.StatusUnauthorized)
				return
			}
			rawToken, _ := extractDeviceBearer(authHeader)
			validate = func() bool {
				return rt.UseCases.Devices.ValidateDeviceToken(r.Context(), rawToken)
			}
			invalidReason = "device_revoked"
		} else {
			cookie, err := r.Cookie(SessionCookieName)
			if err != nil {
				s.logger.Warn(logging.CategorySecurity, "sse session cookie missing")
				http.Error(w, "admin session required", http.StatusUnauthorized)
				return
			}
			if _, err := s.requireSession(r.Context(), cookie.Value); err != nil {
				http.Error(w, "admin session required", http.StatusUnauthorized)
				return
			}
			validate = func() bool {
				_, ok := rt.UseCases.Admin.ValidateSession(r.Context(), cookie.Value)
				return ok
			}
			invalidReason = "session_invalidated"
		}
		topicValue, err := topicFilterValue(r.URL.RawQuery)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rawTopics, err := decodeQueryJSONList(topicValue, 30, 64, "topics")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		topicFilter, err := usecases.NormalizeTopicFilterValues(rawTopics)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			s.logger.Error(logging.CategoryHTTP, "sse streaming unavailable")
			http.Error(w, "streaming unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")

		updates, unsubscribe := rt.Hub.SubscribeFiltered(topicFilter)
		defer unsubscribe()
		if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
			s.logger.Debug(logging.CategoryHTTP, "sse stream disconnected", slog.String("reason", "write_error"))
			return
		}
		flusher.Flush()
		s.logger.Debug(logging.CategoryHTTP, "sse stream connected")

		interval := s.streamKeepaliveInterval
		if interval <= 0 {
			interval = 15 * time.Second
		}
		authCheck := time.NewTicker(interval)
		defer authCheck.Stop()

		for {
			select {
			case event, open := <-updates:
				if !open {
					s.logger.Debug(logging.CategoryHTTP, "sse stream disconnected", slog.String("reason", "hub_closed"))
					return
				}
				if !validate() {
					s.logger.Warn(logging.CategorySecurity, "sse stream terminated", slog.String("reason", invalidReason))
					return
				}
				if event.Refresh {
					data := "{}"
					if event.HistoryRevision > 0 {
						data = fmt.Sprintf(`{"history_revision":%d}`, event.HistoryRevision)
					} else {
						s.logger.Warn(logging.CategoryHTTP, "sse stream overflow refresh emitted")
					}
					if _, err := fmt.Fprintf(w, "event: refresh\ndata: %s\n\n", data); err != nil {
						s.logger.Debug(logging.CategoryHTTP, "sse stream disconnected", slog.String("reason", "write_error"))
						return
					}
					flusher.Flush()
					continue
				}
				data, err := json.Marshal(TickFromEntity(event.Tick))
				if err != nil {
					s.logger.Error(logging.CategoryHTTP, "failed to marshal sse tick event", slog.Any("error", err))
					return
				}
				if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
					s.logger.Debug(logging.CategoryHTTP, "sse stream disconnected", slog.String("reason", "write_error"))
					return
				}
				flusher.Flush()
			case <-authCheck.C:
				if !validate() {
					s.logger.Warn(logging.CategorySecurity, "sse stream terminated", slog.String("reason", invalidReason))
					return
				}
				if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
					s.logger.Debug(logging.CategoryHTTP, "sse stream disconnected", slog.String("reason", "write_error"))
					return
				}
				flusher.Flush()
			case <-r.Context().Done():
				s.logger.Debug(logging.CategoryHTTP, "sse stream disconnected", slog.String("reason", "client_closed"))
				return
			}
		}
	}
}
