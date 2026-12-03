package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Category classifies structured log events by operational subsystem.
type Category string

const (
	CategoryLifecycle   Category = "lifecycle"
	CategoryHTTP        Category = "http"
	CategorySecurity    Category = "security"
	CategoryWatchdog    Category = "watchdog"
	CategoryPersistence Category = "persistence"
)

// Level controls the minimum severity emitted by a Logger.
type Level string

const (
	LevelDebug Level = "debug"
	LevelInfo  Level = "info"
	LevelWarn  Level = "warn"
	LevelError Level = "error"
)

// Format controls the structured log encoding.
type Format string

const (
	FormatJSON Format = "json"
	FormatText Format = "text"
)

// ParseLevel validates and normalizes a log level string. Empty defaults to LevelInfo.
func ParseLevel(raw string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(LevelInfo):
		return LevelInfo, nil
	case string(LevelDebug):
		return LevelDebug, nil
	case string(LevelWarn):
		return LevelWarn, nil
	case string(LevelError):
		return LevelError, nil
	default:
		return "", fmt.Errorf("LOG_LEVEL must be one of debug, info, warn, error")
	}
}

// ParseFormat validates and normalizes a log format string. Empty defaults to FormatJSON.
func ParseFormat(raw string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(FormatJSON):
		return FormatJSON, nil
	case string(FormatText):
		return FormatText, nil
	default:
		return "", fmt.Errorf("LOG_FORMAT must be one of json, text")
	}
}

func toSlogLevel(level Level) slog.Level {
	switch level {
	case LevelDebug:
		return slog.LevelDebug
	case LevelWarn:
		return slog.LevelWarn
	case LevelError:
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// Config configures a central structured Logger.
type Config struct {
	Level        Level
	Format       Format
	Output       io.Writer
	RedactValues []string
}

// Logger emits typed, redacted structured log records.
type Logger struct {
	slog *slog.Logger
}

// CategoryLogger emits structured logs bound to a fixed Category.
type CategoryLogger struct {
	logger   *Logger
	category Category
}

// New constructs a structured Logger with secret redaction enabled.
func New(cfg Config) *Logger {
	out := cfg.Output
	if out == nil {
		out = os.Stderr
	}
	opts := &slog.HandlerOptions{
		Level: toSlogLevel(cfg.Level),
	}
	var base slog.Handler
	if cfg.Format == FormatText {
		base = slog.NewTextHandler(out, opts)
	} else {
		base = slog.NewJSONHandler(out, opts)
	}
	return &Logger{
		slog: slog.New(newRedactingHandler(base, cfg.RedactValues)),
	}
}

// NewNop returns a Logger that discards all records.
func NewNop() *Logger {
	return &Logger{
		slog: slog.New(slog.DiscardHandler),
	}
}

// For returns a CategoryLogger bound to the given Category.
func (l *Logger) For(cat Category) *CategoryLogger {
	return &CategoryLogger{logger: l, category: cat}
}

// Log emits a structured log record at the specified level and category.
func (l *Logger) Log(ctx context.Context, level Level, cat Category, msg string, attrs ...slog.Attr) {
	if l == nil || l.slog == nil {
		return
	}
	slogLevel := toSlogLevel(level)
	if !l.slog.Enabled(ctx, slogLevel) {
		return
	}
	all := make([]slog.Attr, 0, len(attrs)+1)
	all = append(all, slog.String("category", string(cat)))
	all = append(all, attrs...)
	l.slog.LogAttrs(ctx, slogLevel, msg, all...)
}

// Debug emits a debug-level structured log record.
func (l *Logger) Debug(cat Category, msg string, attrs ...slog.Attr) {
	l.Log(context.Background(), LevelDebug, cat, msg, attrs...)
}

// Info emits an info-level structured log record.
func (l *Logger) Info(cat Category, msg string, attrs ...slog.Attr) {
	l.Log(context.Background(), LevelInfo, cat, msg, attrs...)
}

// Warn emits a warn-level structured log record.
func (l *Logger) Warn(cat Category, msg string, attrs ...slog.Attr) {
	l.Log(context.Background(), LevelWarn, cat, msg, attrs...)
}

// Error emits an error-level structured log record.
func (l *Logger) Error(cat Category, msg string, attrs ...slog.Attr) {
	l.Log(context.Background(), LevelError, cat, msg, attrs...)
}

// Debug emits a debug-level record in the bound category.
func (c *CategoryLogger) Debug(msg string, attrs ...slog.Attr) {
	if c == nil {
		return
	}
	c.logger.Debug(c.category, msg, attrs...)
}

// Info emits an info-level record in the bound category.
func (c *CategoryLogger) Info(msg string, attrs ...slog.Attr) {
	if c == nil {
		return
	}
	c.logger.Info(c.category, msg, attrs...)
}

// Warn emits a warn-level record in the bound category.
func (c *CategoryLogger) Warn(msg string, attrs ...slog.Attr) {
	if c == nil {
		return
	}
	c.logger.Warn(c.category, msg, attrs...)
}

// Error emits an error-level record in the bound category.
func (c *CategoryLogger) Error(msg string, attrs ...slog.Attr) {
	if c == nil {
		return
	}
	c.logger.Error(c.category, msg, attrs...)
}
