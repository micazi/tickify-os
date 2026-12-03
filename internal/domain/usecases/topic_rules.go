package usecases

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func validTopicName(name string) bool {
	if name == "" || name == "." || name == ".." || utf8.RuneCountInString(name) > 64 {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '?' || r == '#' {
			return false
		}
	}
	return true
}

// ValidateTopicInput normalizes and validates Topic creation parameters.
func ValidateTopicInput(name, description string) (string, string, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if !validTopicName(name) {
		return "", "", entities.InvalidInput("topic name must be 1 to 64 characters without /, \\, ?, #, or control characters")
	}
	if utf8.RuneCountInString(description) > 2000 {
		return "", "", entities.InvalidInput("topic description must be at most 2000 characters")
	}
	return name, description, nil
}

// NormalizeTopicNames validates, trims, and deduplicates up to 20 topic names case-insensitively.
func NormalizeTopicNames(topics []string) ([]string, error) {
	if len(topics) == 0 {
		return []string{}, nil
	}
	if len(topics) > 20 {
		return nil, entities.InvalidInput("at most 20 topics are allowed")
	}
	result := make([]string, 0, len(topics))
	seen := make(map[string]bool, len(topics))
	for _, raw := range topics {
		trimmed := strings.TrimSpace(raw)
		if !validTopicName(trimmed) {
			return nil, entities.InvalidInput("topics must be 1 to 64 valid characters")
		}
		lower := strings.ToLower(trimmed)
		if !seen[lower] {
			seen[lower] = true
			result = append(result, trimmed)
		}
	}
	return result, nil
}

// NormalizeTopicFilterValues validates, trims, deduplicates, and sorts up to 30 topic filter values.
func NormalizeTopicFilterValues(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) > 30 {
		return nil, entities.InvalidInput("invalid topics filter")
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > 64 {
			return nil, entities.InvalidInput("invalid topics filter")
		}
		lower := strings.ToLower(trimmed)
		if !seen[lower] {
			seen[lower] = true
			result = append(result, lower)
		}
	}
	sort.Strings(result)
	return result, nil
}

func topicSetsEqual(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	setA := make(map[string]bool, len(a))
	for _, item := range a {
		setA[strings.ToLower(item)] = true
	}
	setB := make(map[string]bool, len(b))
	for _, item := range b {
		setB[strings.ToLower(item)] = true
	}
	if len(setA) != len(setB) {
		return false
	}
	for k := range setA {
		if !setB[k] {
			return false
		}
	}
	return true
}
