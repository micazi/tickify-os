package sqlite

import (
	"context"
	"strings"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

const feedTimeSQL = "(substr(created_at,1,19) || '.' || substr(rtrim(substr(created_at,21),'Z') || '000000000',1,9) || 'Z')"
const feedUpdatedSQL = "(substr(t.updated_at,1,19) || '.' || substr(rtrim(substr(t.updated_at,21),'Z') || '000000000',1,9) || 'Z')"
const feedProgressActive = "(p.status='ongoing' OR (p.status='failed' AND p.acknowledged=0 AND " + feedUpdatedSQL + ">?))"

type feedRepo struct{ q queryer }

func feedFilterSQL(f feedFilterRow) (string, []any) {
	var terms []string
	var args []any
	if f.Dates != nil {
		alternatives := make([]string, 0, len(f.Dates))
		for _, interval := range f.Dates {
			switch {
			case interval.From != "" && interval.Until != "":
				alternatives = append(alternatives, "("+feedTimeSQL+">=? AND "+feedTimeSQL+"<?)")
				args = append(args, interval.From, interval.Until)
			case interval.From != "":
				alternatives = append(alternatives, feedTimeSQL+">=?")
				args = append(args, interval.From)
			case interval.Until != "":
				alternatives = append(alternatives, feedTimeSQL+"<?")
				args = append(args, interval.Until)
			default:
				alternatives = append(alternatives, "1")
			}
		}
		if len(alternatives) == 0 {
			terms = append(terms, "0")
		} else {
			terms = append(terms, "("+strings.Join(alternatives, " OR ")+")")
		}
	}
	for _, group := range []struct {
		values []string
		column string
	}{
		{f.Tickers, "t.ticker_id"}, {f.Types, "t.type"},
	} {
		if len(group.values) > 0 {
			terms = append(terms, group.column+" IN "+placeholders(len(group.values)))
			for _, value := range group.values {
				args = append(args, value)
			}
		}
	}
	if len(f.Topics) > 0 {
		terms = append(terms, "EXISTS (SELECT 1 FROM json_each(t.topics_json) topic WHERE topic.type='text' AND unicode_lower(topic.value) IN "+placeholders(len(f.Topics))+")")
		for _, value := range f.Topics {
			args = append(args, value)
		}
	}
	if len(terms) == 0 {
		return "", nil
	}
	return " AND " + strings.Join(terms, " AND "), args
}

const historyScopeSQL = ` FROM ticks t
	LEFT JOIN progress_ticks p ON p.tick_id=t.id
	LEFT JOIN decisions d ON d.tick_id=t.id
	WHERE t.history_hidden_revision IS NULL AND (
		t.type='notification'
		OR (t.type='progress' AND p.parent_tick_id IS NULL AND p.status IN ('completed','failed') AND NOT ` + feedProgressActive + `)
		OR (t.type='decision' AND d.status IN ('chosen','timed_out','cancelled'))
	)`

func historySQL(q feedQueryRow, cutoff string) (string, []any) {
	filters, values := feedFilterSQL(q.Filters)
	query := `SELECT t.id,` + feedTimeSQL + historyScopeSQL + filters
	args := append([]any{cutoff}, values...)
	if q.Cursor != nil {
		query += " AND " + feedTimeSQL + "<=? AND (" + feedTimeSQL + ",t.id)<(?,?)"
		args = append(args, q.Cursor.Created, q.Cursor.Created, q.Cursor.ID)
	}
	query += " ORDER BY " + feedTimeSQL + " DESC,t.id DESC LIMIT ?"
	return query, append(args, q.Limit+1)
}

func feedPositions(ctx context.Context, q queryer, query string, args []any) ([]feedPositionRow, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var positions []feedPositionRow
	for rows.Next() {
		var p feedPositionRow
		if err := rows.Scan(&p.ID, &p.Created); err != nil {
			return nil, err
		}
		positions = append(positions, p)
	}
	return positions, rows.Err()
}

func (r feedRepo) QueryFeed(ctx context.Context, query entities.FeedQuery, failedCutoff string) (entities.FeedPage, *entities.FeedPosition, error) {
	fq := feedQueryToModel(query)
	if fq.TimeZone == "" {
		fq.TimeZone = "UTC"
	}
	out := feedPageRow{
		Items:        []hydratedTickRow{},
		Active:       []hydratedTickRow{},
		Decisions:    []hydratedTickRow{},
		TimeZone:     fq.TimeZone,
		FailedCutoff: failedCutoff,
	}
	var err error
	out.EventSequence, err = r.HistoryWatermark(ctx)
	if err != nil {
		return entities.FeedPage{}, nil, err
	}
	revision, err := r.historyRevision(ctx)
	if err != nil {
		return entities.FeedPage{}, nil, err
	}
	if !fq.ActiveOnly {
		sqlText, args := historySQL(fq, failedCutoff)
		positions, err := feedPositions(ctx, r.q, sqlText, args)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}
		if len(positions) > fq.Limit {
			positions = positions[:fq.Limit]
			last := positions[len(positions)-1]
			out.NextPosition = &last
		}
		itemIDs := make([]string, len(positions))
		for i, p := range positions {
			itemIDs[i] = p.ID
		}
		out.Items, err = loadTicksBatch(ctx, r.q, itemIDs, true)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}
	}
	if fq.Cursor == nil {
		filters, values := feedFilterSQL(fq.Filters)
		activeIDs, err := queryStrings(ctx, r.q, `SELECT t.id FROM ticks t JOIN progress_ticks p ON p.tick_id=t.id
			WHERE t.history_hidden_revision IS NULL AND p.parent_tick_id IS NULL AND `+feedProgressActive+filters+` ORDER BY t.event_sequence DESC`, append([]any{failedCutoff}, values...)...)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}
		out.Active, err = loadTicksBatch(ctx, r.q, activeIDs, true)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}

		decisionIDs, err := queryStrings(ctx, r.q, `SELECT t.id FROM decisions d JOIN ticks t ON t.id=d.tick_id
			WHERE t.history_hidden_revision IS NULL AND d.status='awaiting_decision'`+filters+` ORDER BY t.event_sequence DESC`, values...)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}
		out.Decisions, err = loadTicksBatch(ctx, r.q, decisionIDs, false)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}
	}

	items := make([]entities.Tick, len(out.Items))
	for i, ht := range out.Items {
		t, err := tickToEntity(ht)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}
		items[i] = t
	}
	active := make([]entities.Tick, len(out.Active))
	for i, ht := range out.Active {
		t, err := tickToEntity(ht)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}
		active[i] = t
	}
	decisions := make([]entities.Tick, len(out.Decisions))
	for i, ht := range out.Decisions {
		t, err := tickToEntity(ht)
		if err != nil {
			return entities.FeedPage{}, nil, err
		}
		decisions[i] = t
	}
	var nextPos *entities.FeedPosition
	if out.NextPosition != nil {
		nextPos = &entities.FeedPosition{ID: out.NextPosition.ID, Created: out.NextPosition.Created}
	}
	return entities.FeedPage{
		EventSequence:   out.EventSequence,
		HistoryRevision: revision,
		FilterKey:       query.FilterKey,
		Items:           items,
		Active:          active,
		Decisions:       decisions,
		DateRanges:      query.Filters.Dates,
		TimeZone:        out.TimeZone,
		FailedCutoff:    out.FailedCutoff,
	}, nextPos, nil
}
