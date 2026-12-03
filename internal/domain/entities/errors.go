package entities

import (
	"errors"
	"fmt"
)

var (
	ErrTickerKeyRequired    = errors.New("Ticker Key required")
	ErrInvalidTickerKey     = errors.New("invalid Ticker Key")
	ErrTickerTypeForbidden  = errors.New("Ticker Key does not allow this Tick type")
	ErrTickerTopicForbidden = errors.New("Ticker Key does not allow this topic")
	ErrKeyLookup            = errors.New("could not verify Ticker Key")
	ErrInvalidInput         = errors.New("invalid Tick input")
	ErrConflict             = errors.New("conflicting update or terminal Tick")
	ErrNotFound             = errors.New("Tick not found")
	ErrFeedCursorFilter     = errors.New("feed cursor no longer matches the filters")
	ErrServerShuttingDown   = errors.New("server shutting down")
	ErrInvalidCredentials   = errors.New("invalid credentials")
	ErrInvalidPairingCode   = errors.New("invalid or expired pairing code")
	ErrInvalidDeviceToken   = errors.New("invalid device token")
	ErrSecondFactor         = errors.New("invalid second factor")
	ErrRateLimited          = errors.New("too many attempts; try again in five minutes")
)

type invalidInputError struct{ msg string }

func (e invalidInputError) Error() string { return e.msg }
func (e invalidInputError) Unwrap() error { return ErrInvalidInput }

// InvalidInput returns an unprefixed validation error matching ErrInvalidInput.
func InvalidInput(message string) error { return invalidInputError{msg: message} }

// Conflict returns a conflict error wrapping ErrConflict.
func Conflict(message string) error { return fmt.Errorf("%w: %s", ErrConflict, message) }
