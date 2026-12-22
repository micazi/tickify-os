package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/micazi/tickify-os/internal/core/config"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

type notifyInput struct {
	Authorization string `header:"Authorization" hidden:"true"`
	Body          NotificationTickRequest
}

type progressInput struct {
	Authorization string `header:"Authorization" hidden:"true"`
	ExternalID    string `path:"external_id"`
	Body          ProgressTickRequest
}

type getProgressInput struct {
	Authorization string `header:"Authorization" hidden:"true"`
	ExternalID    string `path:"external_id"`
}

type decisionInput struct {
	Authorization string `header:"Authorization" hidden:"true"`
	Await         bool   `query:"await"`
	Body          DecisionTickRequest
}

type getDecisionInput struct {
	Authorization string `header:"Authorization" hidden:"true"`
	ID            string `path:"id"`
}

type tickOutput struct {
	Status int
	Body   TickResponse
}

func newPublicAPI(mux *recordingMux) huma.API {
	cfg := huma.DefaultConfig("Tickify API", config.Version())
	cfg.Components.Schemas = huma.NewMapRegistry(schemaPrefix, publicSchemaName)
	cfg.Info.Description = "Send Notification, Progress, and Decision Ticks using a Ticker Key. Create Tickers and manage the server in the web dashboard."
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"tickerKey": {
			Type:        "http",
			Scheme:      "bearer",
			Description: "Use your Ticker Key as Authorization: Bearer <key>. The Ticker must allow the requested Tick type.",
		},
	}
	cfg.Security = []map[string][]string{{"tickerKey": {}}}
	return humago.New(mux, cfg)
}

func bearerKey(authorization string) (string, error) {
	key, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || key == "" {
		return "", entities.ErrTickerKeyRequired
	}
	return key, nil
}

func (s *Server) registerPublicRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "create-notification",
		Method:      http.MethodPost,
		Path:        "/api/v1/notify",
		Summary:     "Create an immutable Notification Tick",
	}, func(ctx context.Context, in *notifyInput) (*tickOutput, error) {
		uc := useCases(ctx)
		key, err := bearerKey(in.Authorization)
		if err != nil {
			return nil, s.mapError("create-notification", err, "could not create notification")
		}
		created, err := uc.Notifications.Create(ctx, key, contentFromDTO(in.Body))
		if err != nil {
			return nil, s.mapError("create-notification", err, "could not create notification")
		}
		return &tickOutput{Status: http.StatusCreated, Body: TickFromEntity(created)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-progress",
		Method:      http.MethodPut,
		Path:        "/api/v1/progress/{external_id}",
		Summary:     "Create or update a root or child Progress Tick",
	}, func(ctx context.Context, in *progressInput) (*tickOutput, error) {
		uc := useCases(ctx)
		key, err := bearerKey(in.Authorization)
		if err != nil {
			return nil, s.mapError("update-progress", err, "could not save progress")
		}
		tick, created, err := uc.Progress.Upsert(ctx, key, in.ExternalID, progressInputFromDTO(in.Body))
		if err != nil {
			return nil, s.mapError("update-progress", err, "could not save progress")
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		return &tickOutput{Status: status, Body: TickFromEntity(tick)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-progress",
		Method:      http.MethodGet,
		Path:        "/api/v1/progress/{external_id}",
		Summary:     "Retrieve an owned Progress Tick and its children",
	}, func(ctx context.Context, in *getProgressInput) (*tickOutput, error) {
		uc := useCases(ctx)
		key, err := bearerKey(in.Authorization)
		if err != nil {
			return nil, s.mapError("get-progress", err, "could not load progress")
		}
		tick, err := uc.Progress.Get(ctx, key, in.ExternalID)
		if err != nil {
			return nil, s.mapError("get-progress", err, "could not load progress")
		}
		return &tickOutput{Status: http.StatusOK, Body: TickFromEntity(tick)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-decision",
		Method:      http.MethodPost,
		Path:        "/api/v1/decide",
		Summary:     "Create a Decision Tick; optionally await its resolution",
	}, func(ctx context.Context, in *decisionInput) (*tickOutput, error) {
		uc := useCases(ctx)
		key, err := bearerKey(in.Authorization)
		if err != nil {
			return nil, s.mapError("create-decision", err, "could not create Decision")
		}
		tick, created, err := uc.Decisions.Create(ctx, key, decisionInputFromDTO(in.Body), in.Await)
		if err != nil {
			return nil, s.mapError("create-decision", err, "could not create Decision")
		}
		if in.Await {
			tick, err = uc.Decisions.Wait(ctx, tick.ID, tick.TickerID)
			if err != nil {
				return nil, s.mapError("await-decision", err, "could not await Decision")
			}
		} else {
			tick, err = uc.Decisions.Refresh(ctx, tick)
			if err != nil {
				return nil, s.mapError("refresh-decision", err, "could not expire Decision")
			}
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		return &tickOutput{Status: status, Body: TickFromEntity(tick)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-decision",
		Method:      http.MethodGet,
		Path:        "/api/v1/decisions/{id}",
		Summary:     "Retrieve an owned Decision Tick",
	}, func(ctx context.Context, in *getDecisionInput) (*tickOutput, error) {
		uc := useCases(ctx)
		key, err := bearerKey(in.Authorization)
		if err != nil {
			return nil, s.mapError("get-decision", err, "could not load Decision")
		}
		tick, err := uc.Decisions.Get(ctx, key, in.ID)
		if err != nil {
			return nil, s.mapError("get-decision", err, "could not load Decision")
		}
		return &tickOutput{Status: http.StatusOK, Body: TickFromEntity(tick)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "cancel-decision",
		Method:      http.MethodDelete,
		Path:        "/api/v1/decisions/{id}",
		Summary:     "Cancel an owned Decision without a fallback",
	}, func(ctx context.Context, in *getDecisionInput) (*tickOutput, error) {
		uc := useCases(ctx)
		key, err := bearerKey(in.Authorization)
		if err != nil {
			return nil, s.mapError("cancel-decision", err, "could not cancel Decision")
		}
		tick, err := uc.Decisions.Cancel(ctx, key, in.ID)
		if err != nil {
			return nil, s.mapError("cancel-decision", err, "could not cancel Decision")
		}
		return &tickOutput{Status: http.StatusOK, Body: TickFromEntity(tick)}, nil
	})
}
