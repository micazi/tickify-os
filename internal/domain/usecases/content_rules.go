package usecases

import (
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func ptr[T any](v T) *T        { return &v }
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// ValidateContent normalizes and validates shared Tick content.
func ValidateContent(content *entities.Content) error {
	content.Title = strings.TrimSpace(content.Title)
	if content.Title == "" || utf8.RuneCountInString(content.Title) > 200 {
		return entities.InvalidInput("title must be 1 to 200 characters")
	}
	if utf8.RuneCountInString(content.Message) > 4000 {
		return entities.InvalidInput("message must be at most 4000 characters")
	}
	if content.Priority == "" {
		content.Priority = entities.PriorityNormal
	}
	if content.Priority != entities.PriorityNormal && content.Priority != entities.PriorityHigh && content.Priority != entities.PriorityUrgent {
		return entities.InvalidInput("priority must be normal, high, or urgent")
	}
	if !validWebURL(content.ImageURL) || !validWebURL(content.URL) {
		return entities.InvalidInput("URLs must be HTTP/HTTPS without credentials and at most 2048 characters")
	}
	normalized, err := NormalizeTopicNames(content.Topics)
	if err != nil {
		return err
	}
	content.Topics = normalized
	return nil
}

// validateSharedFields validates shared Tick fields without re-validating Topics
// (so omitted Topics on in-flight migrated v1 Progress updates are preserved).
func validateSharedFields(t *entities.Tick) error {
	content := t.Content()
	content.Topics = nil
	err := ValidateContent(&content)
	t.Title, t.Priority = content.Title, content.Priority
	return err
}

func validateCommon(t *entities.Tick) error {
	content := t.Content()
	err := ValidateContent(&content)
	t.Title, t.Priority, t.Topics = content.Title, content.Priority, content.Topics
	return err
}

func validWebURL(value string) bool {
	if value == "" {
		return true
	}
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && utf8.RuneCountInString(value) <= 2048
}
