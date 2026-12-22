package sqlite_test

import (
	"context"
	"testing"

	"github.com/micazi/tickify-os/internal/data/sqlite"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// Once the callback has succeeded, a caller going away does not stop the
// commit, and Write reports what really happened.
func TestWriteCommitsAfterTheCallerGoesAway(t *testing.T) {
	store, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err = store.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Push().SetInstanceID(ctx, "kept"); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if err != nil {
		t.Errorf("Write after the caller left: %v", err)
	}
	var got string
	if err := store.Read(context.Background(), func(r ports.ReadTx) error {
		settings, err := r.Push().GetSettings(context.Background())
		got = settings.InstanceID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got != "kept" {
		t.Errorf("saved instance id=%q, want %q", got, "kept")
	}
}
