package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/core/config"
	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

const SessionCookieName = "tickify_session"

type apiOriginKey struct{}
type apiSecureKey struct{}

func requestOrigin(ctx context.Context) string {
	origin, _ := ctx.Value(apiOriginKey{}).(string)
	return origin
}

func requestSecure(ctx context.Context) bool {
	secure, _ := ctx.Value(apiSecureKey{}).(bool)
	return secure
}

func (s *Server) withDashboardOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			next.ServeHTTP(w, r)
			return
		}

		origin, secure := s.computeOriginAndSecure(r)
		external := s.config.AllowedOrigin
		if external != "" {
			w.Header().Add("Vary", "Origin")
		}
		origins := r.Header.Values("Origin")
		if len(origins) != 0 && (external != "" || isWriteRequest(r.Method)) {
			allowedOrigin := external
			if allowedOrigin == "" {
				allowedOrigin = origin
			}
			if len(origins) != 1 || allowedOrigin == "" || origins[0] != allowedOrigin {
				s.logger.Warn(logging.CategorySecurity, "dashboard origin rejected",
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
				)
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			if external != "" && s.handleDashboardCORS(w, r, allowedOrigin) {
				return
			}
		}
		ctx := context.WithValue(r.Context(), apiOriginKey{}, origin)
		ctx = context.WithValue(ctx, apiSecureKey{}, secure)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) computeOriginAndSecure(r *http.Request) (string, bool) {
	scheme := "http"
	host := r.Host
	secure := r.TLS != nil
	if r.TLS != nil {
		scheme = "https"
	}

	if s.config.IsReverseProxied {
		protos := r.Header.Values("X-Forwarded-Proto")
		if len(protos) > 1 {
			s.logger.Warn(logging.CategorySecurity, "rejected ambiguous forwarded header", slog.String("header", "X-Forwarded-Proto"))
			return "", secure
		}
		protoVal := ""
		if len(protos) == 1 {
			protoVal = strings.ToLower(strings.TrimSpace(protos[0]))
		}
		if protoVal == "" && r.TLS == nil {
			s.warnMissingForwardedProto.Do(func() {
				s.logger.Warn(logging.CategorySecurity, "IS_REVERSE_PROXIED is enabled but X-Forwarded-Proto is missing; falling back to http and non-Secure cookies — configure your reverse proxy to forward X-Forwarded-Proto")
			})
		} else if protoVal != "" {
			if protoVal != "http" && protoVal != "https" {
				s.logger.Warn(logging.CategorySecurity, "rejected malformed forwarded header", slog.String("header", "X-Forwarded-Proto"))
				return "", secure
			}
			scheme = protoVal
			if protoVal == "https" {
				secure = true
			}
		}

		hosts := r.Header.Values("X-Forwarded-Host")
		if len(hosts) > 1 {
			s.logger.Warn(logging.CategorySecurity, "rejected ambiguous forwarded header", slog.String("header", "X-Forwarded-Host"))
			return "", secure
		}
		if len(hosts) == 1 {
			hostVal := strings.TrimSpace(hosts[0])
			if hostVal != "" {
				if strings.Contains(hostVal, ",") {
					s.logger.Warn(logging.CategorySecurity, "rejected malformed forwarded header", slog.String("header", "X-Forwarded-Host"))
					return "", secure
				}
				host = hostVal
			}
		}

		if r.TLS != nil {
			scheme = "https"
			secure = true
		}
	}

	origin, _ := config.ParseHTTPOrigin(scheme + "://" + host)
	return origin, secure
}

func isWriteRequest(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func (s *Server) handleDashboardCORS(w http.ResponseWriter, r *http.Request, origin string) bool {
	preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
	if preflight {
		w.Header().Add("Vary", "Access-Control-Request-Method")
		w.Header().Add("Vary", "Access-Control-Request-Headers")
		if !validDashboardPreflight(r.Header) {
			s.logger.Warn(logging.CategorySecurity, "cors preflight rejected",
				slog.String("path", r.URL.Path),
			)
			http.Error(w, "preflight not allowed", http.StatusForbidden)
			return true
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	if preflight {
		w.WriteHeader(http.StatusNoContent)
	}
	return preflight
}

func validDashboardPreflight(headers http.Header) bool {
	methods := headers.Values("Access-Control-Request-Method")
	if len(methods) != 1 {
		return false
	}
	switch methods[0] {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
	default:
		return false
	}
	for _, value := range headers.Values("Access-Control-Request-Headers") {
		for name := range strings.SplitSeq(value, ",") {
			trimmed := strings.ToLower(strings.TrimSpace(name))
			if trimmed == "" {
				continue
			}
			switch trimmed {
			case "authorization", "content-type":
			default:
				return false
			}
		}
	}
	return true
}

func (s *Server) requireSession(ctx context.Context, cookieValue string) (entities.AdminPrincipal, error) {
	if cookieValue == "" {
		s.logger.Warn(logging.CategorySecurity, "admin session missing")
		return entities.AdminPrincipal{}, huma.Error401Unauthorized("admin session required")
	}
	principal, err := s.config.UseCases.Admin.AuthenticateSession(ctx, cookieValue)
	if err != nil {
		s.logger.Warn(logging.CategorySecurity, "admin session rejected")
		return entities.AdminPrincipal{}, huma.Error401Unauthorized("admin session required")
	}
	return principal, nil
}

func extractDeviceBearer(authHeader string) (string, bool) {
	token, ok := strings.CutPrefix(authHeader, "Bearer ")
	if !ok || !strings.HasPrefix(token, "tkd_") {
		return "", false
	}
	return token, true
}

func (s *Server) requireDeviceAuth(ctx context.Context, authHeader string) (entities.ClientPrincipal, error) {
	token, ok := extractDeviceBearer(authHeader)
	if !ok {
		s.logger.Warn(logging.CategorySecurity, "device token missing or malformed")
		return entities.ClientPrincipal{}, huma.Error401Unauthorized(entities.ErrInvalidDeviceToken.Error())
	}
	principal, err := s.config.UseCases.Devices.AuthenticateDevice(ctx, token)
	if err != nil {
		s.logger.Warn(logging.CategorySecurity, "device token rejected")
		return entities.ClientPrincipal{}, huma.Error401Unauthorized(entities.ErrInvalidDeviceToken.Error())
	}
	return principal, nil
}

func (s *Server) requireClientAuth(ctx context.Context, cookieValue, authHeader string) (entities.ClientPrincipal, error) {
	if authHeader != "" {
		return s.requireDeviceAuth(ctx, authHeader)
	}
	admin, err := s.requireSession(ctx, cookieValue)
	if err != nil {
		return entities.ClientPrincipal{}, err
	}
	return entities.ClientPrincipal{
		AuthKind:  entities.AuthKindSession,
		Username:  admin.Username,
		TimeZone:  admin.TimeZone,
		TokenHash: admin.TokenHash,
		Actor:     admin.Username,
	}, nil
}
