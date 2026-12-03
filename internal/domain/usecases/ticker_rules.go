package usecases

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

// ValidateTickerInput normalizes and validates Ticker creation parameters.
func ValidateTickerInput(name, description string, allowed []entities.TickType) (string, string, []entities.TickType, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if name == "" || utf8.RuneCountInString(name) > 200 || utf8.RuneCountInString(description) > 2000 {
		return "", "", nil, entities.InvalidInput("Ticker requires a name (1 to 200 characters) and description of at most 2000 characters")
	}
	if allowed == nil {
		allowed = entities.TickerTypes()
	}
	if !entities.ValidTickerTypes(allowed) {
		return "", "", nil, entities.InvalidInput("allowed_types must be a nonempty unique subset of notification, decision, progress")
	}
	return name, description, slices.Clone(allowed), nil
}
