package app

import (
	"context"
	"io/fs"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/usecases"
	"github.com/micazi/tickify-os/internal/server"
)

type Server = App
type Tick = server.TickResponse
type ProgressDetails = server.ProgressDetailsResponse
type DecisionDetails = server.DecisionDetailsResponse
type DecisionOption = server.DecisionOption
type DecisionAuditEvent = server.DecisionAuditEventResponse
type Ticker = server.TickerResponse

func ptr[T any](v T) *T        { return &v }
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func newServer(cfg Config, files fs.FS) (*App, error) {
	return newWithAssets(cfg, files)
}

func (a *App) validSession(v string) bool {
	_, ok := a.useCases.Admin.ValidateSession(context.Background(), v)
	return ok
}

func (a *App) broadcast(tick entities.Tick) {
	a.hub.Publish(tick)
}

func (a *App) useCasesAt(now time.Time) *usecases.Bundle {
	return usecases.New(
		a.store,
		usecases.WithClock(func() time.Time { return now }),
		usecases.WithEventPublisher(a.hub),
		usecases.WithDecisionWaiter(a.hub.DecisionWaiter()),
		usecases.WithShutdownChannel(a.hub.Done()),
	)
}

func (a *App) expireDecisions(ctx context.Context, now time.Time) error {
	return a.useCasesAt(now).Decisions.ExpirePending(ctx)
}

func (a *App) expireStaleJobs(ctx context.Context, now time.Time) error {
	_, err := a.useCasesAt(now).Progress.ExpireStale(ctx)
	return err
}
