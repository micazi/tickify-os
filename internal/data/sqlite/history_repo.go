package sqlite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func (r feedRepo) HistoryWatermark(ctx context.Context) (int64, error) {
	var watermark int64
	err := r.q.QueryRowContext(ctx, `SELECT COALESCE(MAX(event_sequence),0) FROM tick_events`).Scan(&watermark)
	return watermark, err
}

func (r feedRepo) historyRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := r.q.QueryRowContext(ctx, `SELECT COALESCE(MAX(history_hidden_revision),0)
		FROM ticks WHERE history_hidden_revision IS NOT NULL`).Scan(&revision)
	return revision, err
}

func (r feedRepo) HistoryHidden(ctx context.Context, id string) (bool, error) {
	var hidden bool
	err := r.q.QueryRowContext(ctx, `SELECT history_hidden_revision IS NOT NULL FROM ticks WHERE id=?`, id).Scan(&hidden)
	return hidden, mapErr(err)
}

func historyCandidatesSQL(selection entities.HistoryCandidates) (string, []any, error) {
	filters, values := feedFilterSQL(feedQueryToModel(entities.FeedQuery{Filters: selection.Filters}).Filters)
	query := `SELECT t.id` + historyScopeSQL + ` AND t.event_sequence<=?` + filters
	args := append([]any{selection.FailedCutoff, selection.Watermark}, values...)
	if len(selection.IDs) > 0 {
		ids, err := json.Marshal(selection.IDs)
		if err != nil {
			return "", nil, err
		}
		query += ` AND t.id IN (SELECT value FROM json_each(?))`
		args = append(args, string(ids))
	}
	if len(selection.ExcludeIDs) > 0 {
		ids, err := json.Marshal(selection.ExcludeIDs)
		if err != nil {
			return "", nil, err
		}
		query += ` AND t.id NOT IN (SELECT value FROM json_each(?))`
		args = append(args, string(ids))
	}
	return query, args, nil
}

func (r feedRepo) HistoryFingerprint(ctx context.Context, selection entities.HistoryCandidates) (entities.HistoryFingerprint, error) {
	query, args, err := historyCandidatesSQL(selection)
	if err != nil {
		return entities.HistoryFingerprint{}, err
	}
	rows, err := r.q.QueryContext(ctx, query+` ORDER BY t.id`, args...)
	if err != nil {
		return entities.HistoryFingerprint{}, err
	}
	defer rows.Close()
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	var count int64
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return entities.HistoryFingerprint{}, err
		}
		if err := encoder.Encode(id); err != nil {
			return entities.HistoryFingerprint{}, err
		}
		count++
	}
	return entities.HistoryFingerprint{Count: count, Digest: hex.EncodeToString(hash.Sum(nil))}, rows.Err()
}

func (r feedRepo) HideHistory(ctx context.Context, selection entities.HistoryCandidates, count int64) (int64, error) {
	revision, err := r.historyRevision(ctx)
	if err != nil {
		return 0, err
	}
	revision++
	query, args, err := historyCandidatesSQL(selection)
	if err != nil {
		return 0, err
	}
	result, err := r.q.ExecContext(ctx, `UPDATE ticks SET history_hidden_revision=? WHERE id IN (`+query+`)`, append([]any{revision}, args...)...)
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if affected != count {
		return 0, fmt.Errorf("history selection changed during write: expected %d rows, updated %d", count, affected)
	}
	return revision, nil
}
