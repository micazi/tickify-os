package entities

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

// Ticker describes a sending application, its immutable Tick-type permissions,
// and its optional topic allowlist.
type Ticker struct {
	ID               string
	Name             string
	Description      string
	KeyPrefix        string
	CreatedAt        string
	RevokedAt        string
	AllowedTypes     []TickType
	TopicsRestricted bool
	AllowedTopics    []string
}

// AllowsType reports whether the Ticker is permitted to emit kind.
func (t Ticker) AllowsType(kind TickType) bool {
	return slices.Contains(t.AllowedTypes, kind)
}

// AllowsTopic reports whether the Ticker is permitted to emit a Tick for topicName.
// Uses strings.ToLower consistently with persisted topic_name_lower keys.
func (t Ticker) AllowsTopic(topicName string) bool {
	if !t.TopicsRestricted {
		return true
	}
	target := strings.ToLower(strings.TrimSpace(topicName))
	if target == "" {
		return false
	}
	for _, allowed := range t.AllowedTopics {
		if strings.ToLower(allowed) == target {
			return true
		}
	}
	return false
}

var tickerTypes = []TickType{TickNotification, TickProgress, TickDecision}

// TickerTypes returns a copy of all supported Tick types.
func TickerTypes() []TickType { return slices.Clone(tickerTypes) }

// ValidTickerTypes reports whether types is a nonempty unique subset of supported Tick types.
func ValidTickerTypes(types []TickType) bool {
	if len(types) == 0 || len(types) > len(tickerTypes) {
		return false
	}
	for index, kind := range types {
		if !slices.Contains(tickerTypes, kind) || slices.Contains(types[:index], kind) {
			return false
		}
	}
	return true
}

// SHA256Hex computes the lowercase SHA-256 hex digest of value.
func SHA256Hex(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

// TickerKeyDigest computes the SHA-256 hex digest of a raw Ticker Key.
func TickerKeyDigest(key string) string {
	return SHA256Hex(key)
}
