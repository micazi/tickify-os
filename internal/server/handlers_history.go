package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

const maxHistoryBodyBytes = 96 * 1024

type HistorySelectionBody struct {
	IDs []string `json:"ids,omitempty"`
	All bool     `json:"all,omitempty"`
	// ExcludeIDs keeps these root IDs out of an "all" selection.
	ExcludeIDs []string            `json:"exclude_ids,omitempty"`
	FilterKey  string              `json:"filter_key,omitempty"`
	From       string              `json:"from,omitempty"`
	To         string              `json:"to,omitempty"`
	Topics     []string            `json:"topics,omitempty"`
	Tickers    []string            `json:"tickers,omitempty"`
	Types      []entities.TickType `json:"types,omitempty"`
}

func (b HistorySelectionBody) selection() entities.HistorySelection {
	return entities.HistorySelection{
		IDs: b.IDs, All: b.All, ExcludeIDs: b.ExcludeIDs, FilterKey: b.FilterKey,
		Params: entities.FeedParams{From: b.From, To: b.To, Topics: b.Topics, Tickers: b.Tickers, Types: b.Types},
	}
}

type historyPreviewInput struct {
	Session string `cookie:"tickify_session"`
	Body    HistorySelectionBody
}

type historyDeleteInput struct {
	Session string `cookie:"tickify_session"`
	Body    struct {
		HistorySelectionBody
		Confirmation string `json:"confirmation"`
	}
}

type historyPreviewOutput struct {
	Body struct {
		Count        int64  `json:"count"`
		Confirmation string `json:"confirmation,omitempty"`
	}
}

type historyDeleteOutput struct {
	Body struct {
		Count           int64 `json:"count"`
		HistoryRevision int64 `json:"history_revision"`
	}
}

func (s *Server) registerHistoryRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID:  "preview-history-deletion",
		Method:       http.MethodPost,
		Path:         "/api/v1/feed/history/preview",
		Summary:      "Preview the History ticks selected for deletion",
		MaxBodyBytes: maxHistoryBodyBytes,
	}, func(ctx context.Context, in *historyPreviewInput) (*historyPreviewOutput, error) {
		feed := useCases(ctx).Feed
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		preview, err := feed.PreviewHistory(ctx, in.Body.selection())
		if err != nil {
			return nil, s.mapError("preview-history-deletion", err, "could not preview History deletion")
		}
		out := &historyPreviewOutput{}
		out.Body.Count = preview.Count
		out.Body.Confirmation = preview.Confirmation
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:  "delete-history-selection",
		Method:       http.MethodPost,
		Path:         "/api/v1/feed/history/delete",
		Summary:      "Delete a confirmed selection from dashboard History",
		MaxBodyBytes: maxHistoryBodyBytes,
	}, func(ctx context.Context, in *historyDeleteInput) (*historyDeleteOutput, error) {
		feed := useCases(ctx).Feed
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		deleted, err := feed.DeleteHistory(ctx, in.Body.selection(), in.Body.Confirmation)
		if err != nil {
			return nil, s.mapError("delete-history-selection", err, "could not delete History ticks")
		}
		out := &historyDeleteOutput{}
		out.Body.Count = deleted.Count
		out.Body.HistoryRevision = deleted.Revision
		return out, nil
	})
}
