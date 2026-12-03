package usecases

import (
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/ports"
)

// The constructor only stores the runner. This stub provides an identity for comparison.
type bundleTestRunner struct{ ports.TransactionRunner }

func TestNewAdminAndAppearance(t *testing.T) {
	runner := &bundleTestRunner{}
	const secret = "synthetic-configured-secret-for-bundle-test"
	now := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)

	t.Run("configured", func(t *testing.T) {
		bundle := New(runner, WithClock(func() time.Time { return now }), WithSecretKey(secret))
		if bundle.Admin == nil || bundle.Admin.txRunner != runner {
			t.Fatal("admin use case must use the supplied transaction runner")
		}
		if bundle.Appearance == nil || bundle.Appearance.txRunner != runner {
			t.Fatal("appearance use case must use the supplied transaction runner")
		}
		if bundle.Admin.secretKey != secret {
			t.Error("admin use case did not receive the configured secret")
		}
		if bundle.Admin.clock == nil {
			t.Fatal("admin use case has no clock")
		}
		if got := bundle.Admin.clock(); !got.Equal(now) {
			t.Errorf("admin clock returned %v, want %v", got, now)
		}
	})

	t.Run("store only", func(t *testing.T) {
		bundle := New(runner)
		if bundle.Admin == nil || bundle.Admin.txRunner != runner {
			t.Fatal("store-only construction must wire the admin use case")
		}
		if bundle.Appearance == nil || bundle.Appearance.txRunner != runner {
			t.Fatal("store-only construction must wire the appearance use case")
		}
		if bundle.Admin.secretKey != "" {
			t.Error("store-only construction must leave the optional secret empty")
		}
		if bundle.Admin.clock == nil {
			t.Error("store-only construction must wire the default clock")
		}
	})
}
