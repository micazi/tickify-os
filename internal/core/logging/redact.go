package logging

import (
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"
)

// RedactedValue replaces sensitive attribute values and matched secret patterns.
const RedactedValue = "[REDACTED]"

var (
	bearerPattern        = regexp.MustCompile(`(?i)\bbearer\s+\S+`)
	sessionCookiePattern = regexp.MustCompile(`tickify_session=[^;\s,"']+`)
	otpauthPattern       = regexp.MustCompile(`otpauth://\S+`)
	deviceTokenPattern   = regexp.MustCompile(`\btkd_[A-Za-z0-9_-]{16,}\b`)
	pairingURIPattern    = regexp.MustCompile(`tickify://pair[^\s"']+`)
	pairingCodePattern   = regexp.MustCompile(`\b[0-9A-HJKMNP-TV-Z]{4}(?:-[0-9A-HJKMNP-TV-Z]{4}){3}\b`)
)

type redactingHandler struct {
	next             slog.Handler
	secrets          []string
	inSensitiveGroup bool
}

func newRedactingHandler(next slog.Handler, redactValues []string) *redactingHandler {
	seen := make(map[string]struct{}, len(redactValues))
	secrets := make([]string, 0, len(redactValues))
	for _, v := range redactValues {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		secrets = append(secrets, v)
	}
	// Longest-first avoids partial redaction when one secret is a substring of another.
	slices.SortFunc(secrets, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return &redactingHandler{
		next:    next,
		secrets: secrets,
	}
}

func (h *redactingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *redactingHandler) Handle(ctx context.Context, r slog.Record) error {
	clean := slog.NewRecord(r.Time, r.Level, h.scrubString(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(h.sanitizeAttr(a, h.inSensitiveGroup))
		return true
	})
	return h.next.Handle(ctx, clean)
}

func (h *redactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clean[i] = h.sanitizeAttr(a, h.inSensitiveGroup)
	}
	return &redactingHandler{
		next:             h.next.WithAttrs(clean),
		secrets:          h.secrets,
		inSensitiveGroup: h.inSensitiveGroup,
	}
}

func (h *redactingHandler) WithGroup(name string) slog.Handler {
	return &redactingHandler{
		next:             h.next.WithGroup(name),
		secrets:          h.secrets,
		inSensitiveGroup: h.inSensitiveGroup || isSensitiveKey(name),
	}
}

func (h *redactingHandler) sanitizeAttr(a slog.Attr, sensitiveGroup bool) slog.Attr {
	a.Value = a.Value.Resolve()
	sensitive := sensitiveGroup || isSensitiveKey(a.Key)
	if a.Value.Kind() == slog.KindGroup {
		if sensitive {
			return slog.String(a.Key, RedactedValue)
		}
		groupAttrs := a.Value.Group()
		clean := make([]slog.Attr, len(groupAttrs))
		for i, ga := range groupAttrs {
			clean[i] = h.sanitizeAttr(ga, false)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(clean...)}
	}
	if sensitive {
		return slog.String(a.Key, RedactedValue)
	}
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, h.scrubString(a.Value.String()))
	case slog.KindAny:
		if err, ok := a.Value.Any().(error); ok && err != nil {
			return slog.String(a.Key, h.scrubString(err.Error()))
		}
	}
	return a
}

func (h *redactingHandler) scrubString(s string) string {
	if s == "" {
		return s
	}
	for _, secret := range h.secrets {
		if strings.Contains(s, secret) {
			s = strings.ReplaceAll(s, secret, RedactedValue)
		}
	}
	s = bearerPattern.ReplaceAllString(s, "Bearer "+RedactedValue)
	s = sessionCookiePattern.ReplaceAllString(s, "tickify_session="+RedactedValue)
	s = otpauthPattern.ReplaceAllString(s, "otpauth://"+RedactedValue)
	s = deviceTokenPattern.ReplaceAllString(s, RedactedValue)
	s = pairingURIPattern.ReplaceAllString(s, "tickify://pair"+RedactedValue)
	s = pairingCodePattern.ReplaceAllString(s, RedactedValue)
	return s
}

func isSensitiveKey(key string) bool {
	if key == "" {
		return false
	}
	norm := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))
	if norm == "keyprefix" || norm == "tokenprefix" || norm == "sessionversion" || norm == "securecookies" {
		return false
	}
	for _, needle := range []string{
		"password",
		"secret",
		"token",
		"cookie",
		"authorization",
		"tickerkey",
		"devicekey",
		"apikey",
		"recoverycode",
		"pairingcode",
		"pairinguri",
		"codehash",
		"tokenhash",
		"totp",
		"keydigest",
		"credential",
		"bearer",
	} {
		if strings.Contains(norm, needle) {
			return true
		}
	}
	return false
}
