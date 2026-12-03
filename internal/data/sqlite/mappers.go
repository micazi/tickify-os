package sqlite

import (
	"encoding/json"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func tickerToEntity(r tickerRow) entities.Ticker {
	allowed := make([]entities.TickType, len(r.AllowedTypes))
	for i, kind := range r.AllowedTypes {
		allowed[i] = entities.TickType(kind)
	}
	allowedTopics := make([]string, len(r.AllowedTopics))
	copy(allowedTopics, r.AllowedTopics)
	return entities.Ticker{
		ID:               r.ID,
		Name:             r.Name,
		Description:      r.Description,
		KeyPrefix:        r.KeyPrefix,
		CreatedAt:        r.CreatedAt,
		RevokedAt:        r.RevokedAt,
		AllowedTypes:     allowed,
		TopicsRestricted: r.TopicsRestricted,
		AllowedTopics:    allowedTopics,
	}
}

func tickerFromEntity(t entities.Ticker) tickerRow {
	allowed := make([]string, len(t.AllowedTypes))
	for i, kind := range t.AllowedTypes {
		allowed[i] = string(kind)
	}
	allowedTopics := make([]string, len(t.AllowedTopics))
	copy(allowedTopics, t.AllowedTopics)
	return tickerRow{
		ID:               t.ID,
		Name:             t.Name,
		Description:      t.Description,
		KeyPrefix:        t.KeyPrefix,
		CreatedAt:        t.CreatedAt,
		RevokedAt:        t.RevokedAt,
		AllowedTypes:     allowed,
		TopicsRestricted: t.TopicsRestricted,
		AllowedTopics:    allowedTopics,
	}
}

func marshalTopicsJSON(topics []string) (string, error) {
	if len(topics) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(topics)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func tickToEntity(ht hydratedTickRow) (entities.Tick, error) {
	var topics []string
	if ht.Tick.TopicsJSON != "" && ht.Tick.TopicsJSON != "null" {
		if err := json.Unmarshal([]byte(ht.Tick.TopicsJSON), &topics); err != nil {
			return entities.Tick{}, err
		}
	}
	t := entities.Tick{
		ID:            ht.Tick.ID,
		EventSequence: ht.Tick.EventSequence,
		TickerID:      ht.Tick.TickerID,
		TickerName:    ht.Tick.TickerName,
		Type:          entities.TickType(ht.Tick.Type),
		Title:         ht.Tick.Title,
		Message:       ht.Tick.Message,
		ImageURL:      ht.Tick.ImageURL,
		Priority:      entities.Priority(ht.Tick.Priority),
		Topics:        topics,
		URL:           ht.Tick.URL,
		CreatedAt:     ht.Tick.CreatedAt,
		UpdatedAt:     ht.Tick.UpdatedAt,
	}
	if ht.Progress != nil {
		p := ht.Progress
		var children []entities.Tick
		if len(ht.Children) > 0 {
			children = make([]entities.Tick, len(ht.Children))
			for i, child := range ht.Children {
				c, err := tickToEntity(child)
				if err != nil {
					return entities.Tick{}, err
				}
				children[i] = c
			}
		}
		t.Progress = &entities.ProgressDetails{
			ExternalID:               p.ExternalID,
			ParentID:                 p.ParentTickID,
			ProgressType:             entities.ProgressType(p.ProgressType),
			RawTotal:                 p.RawTotal,
			RawCurrent:               p.RawCurrent,
			Percentage:               p.Percentage,
			Allocation:               p.Allocation,
			Status:                   entities.ProgressStatus(p.Status),
			Sequence:                 p.ClientSequence,
			InactivityTimeoutSeconds: p.InactivityTimeoutSeconds,
			LastActivityAt:           p.LastActivityAt,
			Acknowledged:             p.Acknowledged,
			Children:                 children,
		}
	}
	if ht.Decision != nil {
		d := ht.Decision
		opts := make([]entities.DecisionOption, len(ht.Options))
		for i, o := range ht.Options {
			opts[i] = entities.DecisionOption{ID: o.OptionID, Label: o.Label}
		}
		audit := make([]entities.DecisionAuditEvent, len(ht.Audit))
		for i, a := range ht.Audit {
			audit[i] = entities.DecisionAuditEvent{
				Event:    a.Event,
				Actor:    a.Actor,
				OptionID: a.OptionID,
				At:       a.At,
			}
		}
		t.Decision = &entities.DecisionDetails{
			RequestID:        d.RequestID,
			Await:            d.AwaitMode,
			TimeoutSeconds:   d.TimeoutSeconds,
			DeadlineAt:       d.DeadlineAt,
			Options:          opts,
			DefaultOption:    d.DefaultOption,
			Status:           entities.DecisionStatus(d.Status),
			SelectedOption:   d.SelectedOption,
			ResolvedBy:       d.ResolvedBy,
			ResolutionReason: d.ResolutionReason,
			ResolvedAt:       d.ResolvedAt,
			Audit:            audit,
		}
	}
	return t, nil
}

func tickFromEntity(t entities.Tick) (hydratedTickRow, error) {
	topicsRaw, err := marshalTopicsJSON(t.Topics)
	if err != nil {
		return hydratedTickRow{}, err
	}
	ht := hydratedTickRow{
		Tick: tickRow{
			ID:            t.ID,
			TickerID:      t.TickerID,
			TickerName:    t.TickerName,
			EventSequence: t.EventSequence,
			Type:          string(t.Type),
			Title:         t.Title,
			Message:       t.Message,
			ImageURL:      t.ImageURL,
			Priority:      string(t.Priority),
			TopicsJSON:    topicsRaw,
			URL:           t.URL,
			CreatedAt:     t.CreatedAt,
			UpdatedAt:     t.UpdatedAt,
		},
	}
	if t.Progress != nil {
		p := t.Progress
		ht.Progress = &progressRow{
			TickID:                   t.ID,
			TickerID:                 t.TickerID,
			ExternalID:               p.ExternalID,
			ParentTickID:             p.ParentID,
			ProgressType:             string(p.ProgressType),
			RawTotal:                 p.RawTotal,
			RawCurrent:               p.RawCurrent,
			Percentage:               p.Percentage,
			Allocation:               p.Allocation,
			Status:                   string(p.Status),
			ClientSequence:           p.Sequence,
			InactivityTimeoutSeconds: p.InactivityTimeoutSeconds,
			LastActivityAt:           p.LastActivityAt,
			Acknowledged:             p.Acknowledged,
		}
		if len(p.Children) > 0 {
			ht.Children = make([]hydratedTickRow, len(p.Children))
			for i, c := range p.Children {
				childRow, err := tickFromEntity(c)
				if err != nil {
					return hydratedTickRow{}, err
				}
				ht.Children[i] = childRow
			}
		}
	}
	if t.Decision != nil {
		d := t.Decision
		ht.Decision = &decisionRow{
			TickID:           t.ID,
			TickerID:         t.TickerID,
			RequestID:        d.RequestID,
			AwaitMode:        d.Await,
			TimeoutSeconds:   d.TimeoutSeconds,
			DeadlineAt:       d.DeadlineAt,
			DefaultOption:    d.DefaultOption,
			Status:           string(d.Status),
			SelectedOption:   d.SelectedOption,
			ResolvedBy:       d.ResolvedBy,
			ResolutionReason: d.ResolutionReason,
			ResolvedAt:       d.ResolvedAt,
		}
		ht.Options = make([]decisionOptionRow, len(d.Options))
		for i, o := range d.Options {
			ht.Options[i] = decisionOptionRow{
				DecisionID: t.ID,
				OptionID:   o.ID,
				Label:      o.Label,
				Position:   i,
			}
		}
		ht.Audit = make([]decisionAuditRow, len(d.Audit))
		for i, a := range d.Audit {
			ht.Audit[i] = decisionAuditRow{
				DecisionID: t.ID,
				Event:      a.Event,
				Actor:      a.Actor,
				OptionID:   a.OptionID,
				At:         a.At,
			}
		}
	}
	return ht, nil
}

func feedQueryToModel(q entities.FeedQuery) feedQueryRow {
	var cursor *feedPositionRow
	if q.Cursor != nil {
		cursor = &feedPositionRow{ID: q.Cursor.ID, Created: q.Cursor.Created}
	}
	var dates []feedDateRangeRow
	if q.Filters.Dates != nil {
		dates = make([]feedDateRangeRow, len(q.Filters.Dates))
		for i, d := range q.Filters.Dates {
			dates[i] = feedDateRangeRow{From: d.From, Until: d.Until}
		}
	}
	types := make([]string, len(q.Filters.Types))
	for i, kind := range q.Filters.Types {
		types[i] = string(kind)
	}
	if q.Filters.Types == nil {
		types = nil
	}
	return feedQueryRow{
		Limit:  q.Limit,
		Cursor: cursor,
		Filters: feedFilterRow{
			Dates:   dates,
			Topics:  q.Filters.Topics,
			Tickers: q.Filters.Tickers,
			Types:   types,
		},
		ActiveOnly: q.ActiveOnly,
		TimeZone:   q.TimeZone,
	}
}
