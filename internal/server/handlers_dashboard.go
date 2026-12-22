package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

type tickerTypes []string

func (t *tickerTypes) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		return fmt.Errorf("allowed_types cannot be null")
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	*t = values
	return nil
}

type tickerTopics []string

func (t *tickerTopics) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		return fmt.Errorf("allowed_topics cannot be null")
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	*t = values
	return nil
}

type createTickerInput struct {
	Session string `cookie:"tickify_session"`
	Body    struct {
		Name             string       `json:"name"`
		Description      string       `json:"description,omitempty"`
		AllowedTypes     tickerTypes  `json:"allowed_types,omitempty"`
		TopicsRestricted *bool        `json:"topics_restricted,omitempty"`
		AllowedTopics    tickerTopics `json:"allowed_topics,omitempty"`
	}
}

type updateTickerTopicsInput struct {
	Session string `cookie:"tickify_session"`
	ID      string `path:"id"`
	Body    struct {
		TopicsRestricted *bool        `json:"topics_restricted"`
		AllowedTopics    tickerTopics `json:"allowed_topics,omitempty"`
	}
}

type tickerOutput struct{ Body TickerResponse }

type createTopicInput struct {
	Session string `cookie:"tickify_session"`
	Body    struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}
}

type topicOutput struct{ Body TopicResponse }

type topicListOutput struct {
	Body struct {
		Topics []TopicResponse `json:"topics"`
	}
}

type deleteTopicInput struct {
	Session string `cookie:"tickify_session"`
	Name    string `path:"name"`
}

type createTickerOutput struct{ Body CreatedTickerResponse }

type tickerListOutput struct {
	Body struct {
		Tickers []TickerResponse `json:"tickers"`
	}
}

type revokeTickerInput struct {
	Session string `cookie:"tickify_session"`
	ID      string `path:"id"`
}

type clientAuthInput struct {
	Session       string `cookie:"tickify_session"`
	Authorization string `header:"Authorization" hidden:"true"`
}

type feedInput struct {
	Session       string `cookie:"tickify_session"`
	Authorization string `header:"Authorization" hidden:"true"`
	FeedRequestQuery
	topicsQueryErr error
}

func (in *feedInput) Resolve(ctx huma.Context) []error {
	// Preserve errors that Huma's query binder treats as an omitted value.
	in.Topics, in.topicsQueryErr = topicFilterValue(ctx.URL().RawQuery)
	return nil
}

type feedOutput struct{ Body FeedPageResponse }

type respondDecisionInput struct {
	Session       string `cookie:"tickify_session"`
	Authorization string `header:"Authorization" hidden:"true"`
	ID            string `path:"id"`
	Body          struct {
		OptionID string `json:"option_id"`
	}
}

type ackProgressInput struct {
	Session       string `cookie:"tickify_session"`
	Authorization string `header:"Authorization" hidden:"true"`
	ID            string `path:"id"`
}

func (s *Server) registerDashboardRoutes(api huma.API) {
	s.registerHistoryRoutes(api)

	huma.Register(api, huma.Operation{
		OperationID:   "create-ticker",
		Method:        http.MethodPost,
		Path:          "/api/v1/tickers",
		Summary:       "Register a sending app and create its Ticker Key",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createTickerInput) (*createTickerOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		var allowed []entities.TickType
		if in.Body.AllowedTypes != nil {
			allowed = make([]entities.TickType, len(in.Body.AllowedTypes))
			for i, kind := range in.Body.AllowedTypes {
				allowed[i] = entities.TickType(kind)
			}
		}
		ticker, key, err := uc.Tickers.CreateWithTopics(ctx, in.Body.Name, in.Body.Description, allowed, in.Body.TopicsRestricted, in.Body.AllowedTopics)
		if err != nil {
			return nil, s.mapError("create-ticker", err, "could not create Ticker")
		}
		dto := tickerFromEntity(ticker)
		s.logger.Info(logging.CategorySecurity, "ticker created",
			slog.String("ticker_id", dto.ID),
			slog.String("key_prefix", dto.KeyPrefix),
		)
		return &createTickerOutput{
			Body: CreatedTickerResponse{
				ID:               dto.ID,
				Name:             dto.Name,
				Description:      dto.Description,
				KeyPrefix:        dto.KeyPrefix,
				CreatedAt:        dto.CreatedAt,
				AllowedTypes:     dto.AllowedTypes,
				TopicsRestricted: dto.TopicsRestricted,
				AllowedTopics:    dto.AllowedTopics,
				Key:              key,
			},
		}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-tickers",
		Method:      http.MethodGet,
		Path:        "/api/v1/tickers",
		Summary:     "List registered apps",
	}, func(ctx context.Context, in *clientAuthInput) (*tickerListOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireClientAuth(ctx, in.Session, in.Authorization); err != nil {
			return nil, err
		}
		tickers, err := uc.Tickers.List(ctx)
		if err != nil {
			return nil, s.mapError("list-tickers", err, "could not list Tickers")
		}
		out := &tickerListOutput{}
		out.Body.Tickers = make([]TickerResponse, len(tickers))
		for i, t := range tickers {
			out.Body.Tickers[i] = tickerFromEntity(t)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "revoke-ticker",
		Method:        http.MethodDelete,
		Path:          "/api/v1/tickers/{id}",
		Summary:       "Revoke a Ticker Key",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *revokeTickerInput) (*struct{}, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		found, err := uc.Tickers.Revoke(ctx, in.ID)
		if err != nil {
			return nil, s.mapError("revoke-ticker", err, "could not revoke Ticker")
		}
		if !found {
			return nil, huma.Error404NotFound("Ticker not found")
		}
		s.logger.Info(logging.CategorySecurity, "ticker revoked", slog.String("ticker_id", in.ID))
		return &struct{}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-ticker-topics",
		Method:      http.MethodPut,
		Path:        "/api/v1/tickers/{id}/topics",
		Summary:     "Update a Ticker's topic allowlist",
	}, func(ctx context.Context, in *updateTickerTopicsInput) (*tickerOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		if in.Body.TopicsRestricted == nil {
			return nil, huma.Error400BadRequest("topics_restricted is required")
		}
		updated, found, err := uc.Tickers.UpdateTopics(ctx, in.ID, *in.Body.TopicsRestricted, in.Body.AllowedTopics)
		if err != nil {
			return nil, s.mapError("update-ticker-topics", err, "could not update Ticker topics")
		}
		if !found {
			return nil, huma.Error404NotFound("Ticker not found")
		}
		s.logger.Info(logging.CategorySecurity, "ticker topics updated",
			slog.String("ticker_id", in.ID),
			slog.Bool("topics_restricted", updated.TopicsRestricted),
			slog.Int("allowed_topic_count", len(updated.AllowedTopics)),
		)
		return &tickerOutput{Body: tickerFromEntity(updated)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-topics",
		Method:      http.MethodGet,
		Path:        "/api/v1/topics",
		Summary:     "List managed Topics",
	}, func(ctx context.Context, in *clientAuthInput) (*topicListOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireClientAuth(ctx, in.Session, in.Authorization); err != nil {
			return nil, err
		}
		topics, err := uc.Topics.List(ctx)
		if err != nil {
			return nil, s.mapError("list-topics", err, "could not list Topics")
		}
		out := &topicListOutput{}
		out.Body.Topics = make([]TopicResponse, len(topics))
		for i, topic := range topics {
			out.Body.Topics[i] = topicFromEntity(topic)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-topic",
		Method:        http.MethodPost,
		Path:          "/api/v1/topics",
		Summary:       "Create a managed Topic",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createTopicInput) (*topicOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		topic, err := uc.Topics.Create(ctx, in.Body.Name, in.Body.Description)
		if err != nil {
			return nil, s.mapError("create-topic", err, "could not create Topic")
		}
		s.logger.Info(logging.CategorySecurity, "topic created", slog.String("topic", topic.Name))
		return &topicOutput{Body: topicFromEntity(topic)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "delete-topic",
		Method:        http.MethodDelete,
		Path:          "/api/v1/topics/{name}",
		Summary:       "Delete a managed Topic",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *deleteTopicInput) (*struct{}, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		found, err := uc.Topics.Delete(ctx, in.Name)
		if err != nil {
			return nil, s.mapError("delete-topic", err, "could not delete Topic")
		}
		if !found {
			return nil, huma.Error404NotFound("Topic not found")
		}
		s.logger.Info(logging.CategorySecurity, "topic deleted", slog.String("topic", in.Name))
		return &struct{}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-feed",
		Method:      http.MethodGet,
		Path:        "/api/v1/feed",
		Summary:     "Read a filtered root-Tick feed and live watermark",
	}, func(ctx context.Context, in *feedInput) (*feedOutput, error) {
		uc := useCases(ctx)
		principal, err := s.requireClientAuth(ctx, in.Session, in.Authorization)
		if err != nil {
			return nil, err
		}
		if in.topicsQueryErr != nil {
			return nil, s.mapError("list-feed", in.topicsQueryErr, "could not load feed")
		}
		params, err := FeedParamsFromQuery(in.FeedRequestQuery)
		if err != nil {
			return nil, s.mapError("list-feed", err, "could not load feed")
		}
		page, err := uc.Feed.List(ctx, params, principal.TimeZone)
		if err != nil {
			return nil, s.mapError("list-feed", err, "could not load feed")
		}
		return &feedOutput{Body: feedPageFromEntity(page)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "respond-decision",
		Method:      http.MethodPost,
		Path:        "/api/v1/decisions/{id}/respond",
		Summary:     "Choose a Decision option",
	}, func(ctx context.Context, in *respondDecisionInput) (*tickOutput, error) {
		uc := useCases(ctx)
		principal, err := s.requireClientAuth(ctx, in.Session, in.Authorization)
		if err != nil {
			return nil, err
		}
		tick, err := uc.Decisions.Respond(ctx, in.ID, in.Body.OptionID, principal.Actor)
		if err != nil {
			return nil, s.mapError("respond-decision", err, "could not resolve Decision")
		}
		return &tickOutput{Status: http.StatusOK, Body: TickFromEntity(tick)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "acknowledge-progress",
		Method:      http.MethodPost,
		Path:        "/api/v1/progress/{id}/ack",
		Summary:     "Acknowledge a failed root Progress Tick",
	}, func(ctx context.Context, in *ackProgressInput) (*tickOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireClientAuth(ctx, in.Session, in.Authorization); err != nil {
			return nil, err
		}
		tick, err := uc.Progress.Acknowledge(ctx, in.ID)
		if err != nil {
			return nil, s.mapError("acknowledge-progress", err, "could not acknowledge progress")
		}
		return &tickOutput{Status: http.StatusOK, Body: TickFromEntity(tick)}, nil
	})
}
