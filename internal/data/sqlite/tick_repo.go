package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

const batchChunkSize = 250

type notificationRepo struct{ q queryer }

func (r notificationRepo) Insert(ctx context.Context, tick entities.Tick, now time.Time) (entities.Tick, error) {
	topicsRaw, err := marshalTopicsJSON(tick.Topics)
	if err != nil {
		return entities.Tick{}, err
	}
	row := tickRow{
		TickerID:   tick.TickerID,
		TickerName: tick.TickerName,
		Type:       string(entities.TickNotification),
		Title:      tick.Title,
		Message:    tick.Message,
		ImageURL:   tick.ImageURL,
		Priority:   string(tick.Priority),
		TopicsJSON: topicsRaw,
		URL:        tick.URL,
	}
	if err := insertBaseTick(ctx, r.q, &row, now); err != nil {
		return entities.Tick{}, err
	}
	if err := recordTickEvent(ctx, r.q, &row, now); err != nil {
		return entities.Tick{}, err
	}
	tick.ID = row.ID
	tick.EventSequence = row.EventSequence
	tick.CreatedAt = row.CreatedAt
	tick.UpdatedAt = row.UpdatedAt
	return tick, nil
}

func insertBaseTick(ctx context.Context, q execer, row *tickRow, now time.Time) error {
	if row.ID == "" {
		id, err := newID()
		if err != nil {
			return err
		}
		row.ID = id
	}
	row.CreatedAt = stamp(now)
	row.UpdatedAt = row.CreatedAt
	if row.TopicsJSON == "" || row.TopicsJSON == "null" {
		row.TopicsJSON = "[]"
	}
	_, err := q.ExecContext(ctx,
		`INSERT INTO ticks(id,ticker_id,type,title,message,image_url,priority,topics_json,url,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		row.ID, row.TickerID, row.Type, row.Title, row.Message, row.ImageURL, row.Priority, row.TopicsJSON, row.URL, row.CreatedAt, row.UpdatedAt,
	)
	return err
}

func recordTickEvent(ctx context.Context, q execer, row *tickRow, now time.Time) error {
	row.UpdatedAt = stamp(now)
	if row.TopicsJSON == "" || row.TopicsJSON == "null" {
		row.TopicsJSON = "[]"
	}
	result, err := q.ExecContext(ctx, `INSERT INTO tick_events(tick_id,created_at) VALUES(?,?)`, row.ID, row.UpdatedAt)
	if err != nil {
		return err
	}
	row.EventSequence, err = result.LastInsertId()
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx,
		`UPDATE ticks SET event_sequence=?,title=?,message=?,image_url=?,priority=?,topics_json=?,url=?,updated_at=? WHERE id=?`,
		row.EventSequence, row.Title, row.Message, row.ImageURL, row.Priority, row.TopicsJSON, row.URL, row.UpdatedAt, row.ID,
	)
	return err
}

func loadTick(ctx context.Context, q queryer, id string, withChildren bool) (hydratedTickRow, error) {
	ticks, err := loadTicksBatch(ctx, q, []string{id}, withChildren)
	if err != nil {
		return hydratedTickRow{}, err
	}
	if len(ticks) == 0 {
		return hydratedTickRow{}, sql.ErrNoRows
	}
	return ticks[0], nil
}

func loadTicksBatch(ctx context.Context, q queryer, ids []string, withChildren bool) ([]hydratedTickRow, error) {
	if len(ids) == 0 {
		return []hydratedTickRow{}, nil
	}
	byID := make(map[string]hydratedTickRow, len(ids))
	for start := 0; start < len(ids); start += batchChunkSize {
		end := min(start+batchChunkSize, len(ids))
		if err := loadTicksChunk(ctx, q, ids[start:end], withChildren, byID); err != nil {
			return nil, err
		}
	}
	out := make([]hydratedTickRow, 0, len(ids))
	for _, id := range ids {
		if tick, ok := byID[id]; ok {
			out = append(out, tick)
		}
	}
	return out, nil
}

func loadTicksChunk(ctx context.Context, q queryer, ids []string, withChildren bool, out map[string]hydratedTickRow) error {
	ph := placeholders(len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	rows, err := q.QueryContext(ctx, `
		SELECT t.id, t.ticker_id, k.name, t.event_sequence, t.type, t.title, t.message, t.image_url, t.priority, t.topics_json, t.url, t.created_at, t.updated_at
		FROM ticks t
		JOIN tickers k ON k.id = t.ticker_id
		WHERE t.id IN `+ph, args...)
	if err != nil {
		return err
	}
	var progressIDs, decisionIDs []string
	ticksMap := make(map[string]hydratedTickRow, len(ids))
	for rows.Next() {
		var r tickRow
		if err := rows.Scan(&r.ID, &r.TickerID, &r.TickerName, &r.EventSequence, &r.Type, &r.Title, &r.Message, &r.ImageURL, &r.Priority, &r.TopicsJSON, &r.URL, &r.CreatedAt, &r.UpdatedAt); err != nil {
			rows.Close()
			return err
		}
		ticksMap[r.ID] = hydratedTickRow{Tick: r}
		switch r.Type {
		case "progress":
			progressIDs = append(progressIDs, r.ID)
		case "decision":
			decisionIDs = append(decisionIDs, r.ID)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	if len(progressIDs) > 0 {
		if err := hydrateProgressBatch(ctx, q, progressIDs, withChildren, ticksMap); err != nil {
			return err
		}
	}
	if len(decisionIDs) > 0 {
		if err := hydrateDecisionBatch(ctx, q, decisionIDs, ticksMap); err != nil {
			return err
		}
	}
	for id, tick := range ticksMap {
		out[id] = tick
	}
	return nil
}

func hydrateProgressBatch(ctx context.Context, q queryer, ids []string, withChildren bool, ticksMap map[string]hydratedTickRow) error {
	ph := placeholders(len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	rows, err := q.QueryContext(ctx, `
		SELECT tick_id, ticker_id, external_id, parent_tick_id, progress_type, raw_total, raw_current, percentage, allocation, status, client_sequence, request_hash, inactivity_timeout_seconds, last_activity_at, acknowledged
		FROM progress_ticks
		WHERE tick_id IN `+ph, args...)
	if err != nil {
		return err
	}
	progressRows := make(map[string]progressRow, len(ids))
	for rows.Next() {
		var r progressRow
		if err := rows.Scan(&r.TickID, &r.TickerID, &r.ExternalID, &r.ParentTickID, &r.ProgressType, &r.RawTotal, &r.RawCurrent, &r.Percentage, &r.Allocation, &r.Status, &r.ClientSequence, &r.RequestHash, &r.InactivityTimeoutSeconds, &r.LastActivityAt, &r.Acknowledged); err != nil {
			rows.Close()
			return err
		}
		progressRows[r.TickID] = r
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	childrenByParent := make(map[string][]hydratedTickRow)
	if withChildren {
		childRows, err := q.QueryContext(ctx, `
			SELECT tick_id, parent_tick_id
			FROM progress_ticks
			WHERE parent_tick_id IN `+ph+`
			ORDER BY external_id
		`, args...)
		if err != nil {
			return err
		}
		var childIDs []string
		var parentLinks [][2]string
		for childRows.Next() {
			var childID, parentID string
			if err := childRows.Scan(&childID, &parentID); err != nil {
				childRows.Close()
				return err
			}
			childIDs = append(childIDs, childID)
			parentLinks = append(parentLinks, [2]string{childID, parentID})
		}
		err = childRows.Err()
		childRows.Close()
		if err != nil {
			return err
		}
		if len(childIDs) > 0 {
			loadedChildren, err := loadTicksBatch(ctx, q, childIDs, false)
			if err != nil {
				return err
			}
			childMap := make(map[string]hydratedTickRow, len(loadedChildren))
			for _, c := range loadedChildren {
				childMap[c.Tick.ID] = c
			}
			for _, link := range parentLinks {
				if c, ok := childMap[link[0]]; ok {
					childrenByParent[link[1]] = append(childrenByParent[link[1]], c)
				}
			}
		}
	}

	for id, pRow := range progressRows {
		row := pRow
		ht := ticksMap[id]
		ht.Progress = &row
		ht.Children = childrenByParent[id]
		ticksMap[id] = ht
	}
	return nil
}

func hydrateDecisionBatch(ctx context.Context, q queryer, ids []string, ticksMap map[string]hydratedTickRow) error {
	ph := placeholders(len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	rows, err := q.QueryContext(ctx, `
		SELECT tick_id, ticker_id, request_id, request_hash, await_mode, timeout_seconds, deadline_at, default_option, status, selected_option, resolved_by, resolution_reason, resolved_at
		FROM decisions
		WHERE tick_id IN `+ph, args...)
	if err != nil {
		return err
	}
	decRows := make(map[string]decisionRow, len(ids))
	for rows.Next() {
		var r decisionRow
		if err := rows.Scan(&r.TickID, &r.TickerID, &r.RequestID, &r.RequestHash, &r.AwaitMode, &r.TimeoutSeconds, &r.DeadlineAt, &r.DefaultOption, &r.Status, &r.SelectedOption, &r.ResolvedBy, &r.ResolutionReason, &r.ResolvedAt); err != nil {
			rows.Close()
			return err
		}
		decRows[r.TickID] = r
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	optRows, err := q.QueryContext(ctx, `
		SELECT decision_id, option_id, label, position
		FROM decision_options
		WHERE decision_id IN `+ph+`
		ORDER BY position
	`, args...)
	if err != nil {
		return err
	}
	optsByDec := make(map[string][]decisionOptionRow, len(ids))
	for optRows.Next() {
		var o decisionOptionRow
		if err := optRows.Scan(&o.DecisionID, &o.OptionID, &o.Label, &o.Position); err != nil {
			optRows.Close()
			return err
		}
		optsByDec[o.DecisionID] = append(optsByDec[o.DecisionID], o)
	}
	err = optRows.Err()
	optRows.Close()
	if err != nil {
		return err
	}

	auditRows, err := q.QueryContext(ctx, `
		SELECT decision_id, event, actor, option_id, at
		FROM decision_audit
		WHERE decision_id IN `+ph+`
		ORDER BY id
	`, args...)
	if err != nil {
		return err
	}
	auditByDec := make(map[string][]decisionAuditRow, len(ids))
	for auditRows.Next() {
		var a decisionAuditRow
		if err := auditRows.Scan(&a.DecisionID, &a.Event, &a.Actor, &a.OptionID, &a.At); err != nil {
			auditRows.Close()
			return err
		}
		auditByDec[a.DecisionID] = append(auditByDec[a.DecisionID], a)
	}
	err = auditRows.Err()
	auditRows.Close()
	if err != nil {
		return err
	}

	for id, dRow := range decRows {
		row := dRow
		ht := ticksMap[id]
		ht.Decision = &row
		ht.Options = optsByDec[id]
		if ht.Options == nil {
			ht.Options = []decisionOptionRow{}
		}
		ht.Audit = auditByDec[id]
		if ht.Audit == nil {
			ht.Audit = []decisionAuditRow{}
		}
		ticksMap[id] = ht
	}
	return nil
}
