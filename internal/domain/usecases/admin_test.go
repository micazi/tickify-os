package usecases_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

func TestReadableContentColorAndAppearanceValidation(t *testing.T) {
	if got := entities.ReadableContentColor("#FFFFFF"); got != "#062319" {
		t.Fatalf("light background content color = %q, want #062319", got)
	}
	if got := entities.ReadableContentColor("#00345F"); got != "#FFFFFF" {
		t.Fatalf("dark background content color = %q, want #FFFFFF", got)
	}
	b := usecases.New(newFakeTxRunner())
	if _, err := b.Appearance.SetColors(context.Background(), "#FFF", "#000000"); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected invalid hex color error, got %v", err)
	}
	if _, err := b.Appearance.UploadLogo(context.Background(), "sepia", "image/png", "AAAA"); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected invalid logo mode error, got %v", err)
	}
	if _, err := b.Appearance.UploadLogo(context.Background(), "light", "image/jpeg", base64.StdEncoding.EncodeToString([]byte("nope"))); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected invalid mime error, got %v", err)
	}
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.Black)
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Appearance.UploadLogo(context.Background(), "light", "image/png", "not-base64!"); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected invalid base64 error, got %v", err)
	}
}

func TestAdminPreferencesAndPasswordValidation(t *testing.T) {
	b := usecases.New(newFakeTxRunner(), usecases.WithSecretKey("test-secret-key-with-at-least-32-bytes"))
	ctx := context.Background()

	if _, err := b.Admin.ChangePassword(ctx, "old", "short", "ua"); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected password length error, got %v", err)
	}
	if _, err := b.Admin.UpdatePreferences(ctx, "fr", "system", "UTC"); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected language error, got %v", err)
	}
	if _, err := b.Admin.UpdatePreferences(ctx, "de", "sepia", "UTC"); !errors.Is(err, entities.ErrInvalidInput) || !strings.Contains(err.Error(), "theme") {
		t.Fatalf("expected German language to pass validation and fail on theme, got %v", err)
	}
	if _, err := b.Admin.UpdatePreferences(ctx, "en", "sepia", "UTC"); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected theme error, got %v", err)
	}
	if _, err := b.Admin.UpdatePreferences(ctx, "en", "dark", "Mars/Olympus"); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected timezone error, got %v", err)
	}
	for _, blank := range []string{"", "   "} {
		if _, err := b.Admin.UpdatePreferences(ctx, "en", "dark", blank); !errors.Is(err, entities.ErrInvalidInput) {
			t.Fatalf("expected timezone error for %q, got %v", blank, err)
		}
	}
	if _, err := b.Admin.AuthenticateSession(ctx, "invalid-token"); !errors.Is(err, entities.ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for malformed token, got %v", err)
	}
}

func TestAdminSessionHashDeterministic(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	_ = now
	if h1, h2 := entities.SessionHash("abc"), entities.SessionHash("abc"); h1 != h2 || len(h1) != 64 {
		t.Fatalf("unexpected session hash: %q vs %q", h1, h2)
	}
}

func TestAdminLoginRateLimitToggle(t *testing.T) {
	ctx := context.Background()

	t.Run("enabled by default", func(t *testing.T) {
		store := newMemDeviceStore("test-password")
		b := usecases.New(store, usecases.WithSecretKey("test-secret-key-with-at-least-32-bytes"))
		for i := 0; i < 5; i++ {
			if _, err := b.Admin.Login(ctx, "admin", "wrong-password", "", "ua"); !errors.Is(err, entities.ErrInvalidCredentials) {
				t.Fatalf("attempt %d: expected ErrInvalidCredentials, got %v", i, err)
			}
		}
		if _, err := b.Admin.Login(ctx, "admin", "test-password", "", "ua"); !errors.Is(err, entities.ErrRateLimited) {
			t.Fatalf("expected ErrRateLimited after 5 failures, got %v", err)
		}
	})

	t.Run("disabled allows repeated attempts and leaves pairing rate limited", func(t *testing.T) {
		store := newMemDeviceStore("test-password")
		b := usecases.New(
			store,
			usecases.WithSecretKey("test-secret-key-with-at-least-32-bytes"),
			usecases.WithAdminLoginRateLimit(false),
		)
		for i := 0; i < 6; i++ {
			if _, err := b.Admin.Login(ctx, "admin", "wrong-password", "", "ua"); !errors.Is(err, entities.ErrInvalidCredentials) {
				t.Fatalf("attempt %d: expected ErrInvalidCredentials, got %v", i, err)
			}
		}
		res, err := b.Admin.Login(ctx, "admin", "test-password", "", "ua")
		if err != nil {
			t.Fatalf("expected valid login to succeed when rate limit disabled, got %v", err)
		}
		if !res.Authenticated || res.Token.Value == "" {
			t.Fatalf("expected authenticated login result, got %+v", res)
		}

		if _, err := b.Devices.CreatePairing(ctx, "test-password"); err != nil {
			t.Fatalf("CreatePairing() error = %v", err)
		}
		for i := 0; i < 10; i++ {
			if _, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{Code: "INVALID-CODE"}); !errors.Is(err, entities.ErrInvalidPairingCode) {
				t.Fatalf("pair attempt %d: expected ErrInvalidPairingCode, got %v", i, err)
			}
		}
		if _, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{Code: "INVALID-CODE"}); !errors.Is(err, entities.ErrRateLimited) {
			t.Fatalf("expected ErrRateLimited on device pairing even when admin login rate limit is disabled, got %v", err)
		}
	})
}
