package sqlite

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

type tickerRepo struct{ q queryer }

func (r tickerRepo) Insert(ctx context.Context, ticker entities.Ticker, keyDigest string) (entities.Ticker, error) {
	row := tickerFromEntity(ticker)
	id, err := newID()
	if err != nil {
		return entities.Ticker{}, err
	}
	keyID, err := newID()
	if err != nil {
		return entities.Ticker{}, err
	}
	row.ID = id
	restrictedInt := 0
	if row.TopicsRestricted {
		restrictedInt = 1
	}
	if _, err := r.q.ExecContext(ctx, `INSERT INTO tickers(id,name,description,created_at,topics_restricted) VALUES(?,?,?,?,?)`,
		id, row.Name, row.Description, row.CreatedAt, restrictedInt); err != nil {
		return entities.Ticker{}, err
	}
	if _, err := r.q.ExecContext(ctx, `INSERT INTO ticker_keys(id,ticker_id,key_hash,key_prefix,created_at) VALUES(?,?,?,?,?)`,
		keyID, id, keyDigest, row.KeyPrefix, row.CreatedAt); err != nil {
		return entities.Ticker{}, err
	}
	for _, kind := range row.AllowedTypes {
		if _, err := r.q.ExecContext(ctx, `INSERT INTO ticker_allowed_types VALUES(?,?)`, id, kind); err != nil {
			return entities.Ticker{}, err
		}
	}
	for _, topicName := range row.AllowedTopics {
		if _, err := r.q.ExecContext(ctx, `INSERT INTO ticker_allowed_topics(ticker_id,topic_name_lower) VALUES(?,?)`, id, strings.ToLower(topicName)); err != nil {
			return entities.Ticker{}, err
		}
	}
	return tickerToEntity(row), nil
}

func (r tickerRepo) FindByKeyDigest(ctx context.Context, keyDigest string) (entities.Ticker, error) {
	var row tickerRow
	var typesCSV string
	var restrictedInt int
	err := r.q.QueryRowContext(ctx, `
		SELECT t.id, t.name, t.description, k.key_prefix, t.created_at, COALESCE(t.revoked_at,''), t.topics_restricted, COALESCE(GROUP_CONCAT(a.tick_type), '')
		FROM tickers t
		JOIN ticker_keys k ON k.ticker_id = t.id
		LEFT JOIN ticker_allowed_types a ON a.ticker_id = t.id
		WHERE k.key_hash = ? AND t.revoked_at IS NULL
		GROUP BY t.id
	`, keyDigest).Scan(&row.ID, &row.Name, &row.Description, &row.KeyPrefix, &row.CreatedAt, &row.RevokedAt, &restrictedInt, &typesCSV)
	if err != nil {
		return entities.Ticker{}, mapErr(err)
	}
	row.TopicsRestricted = restrictedInt != 0
	row.AllowedTypes = parseAllowedTypes(typesCSV)
	allowedTopics, err := r.loadAllowedTopics(ctx, []string{row.ID})
	if err != nil {
		return entities.Ticker{}, err
	}
	row.AllowedTopics = allowedTopics[row.ID]
	return tickerToEntity(row), nil
}

func (r tickerRepo) FindByID(ctx context.Context, id string) (entities.Ticker, error) {
	var row tickerRow
	var typesCSV string
	var restrictedInt int
	err := r.q.QueryRowContext(ctx, `
		SELECT t.id, t.name, t.description, k.key_prefix, t.created_at, COALESCE(t.revoked_at,''), t.topics_restricted, COALESCE(GROUP_CONCAT(a.tick_type), '')
		FROM tickers t
		JOIN ticker_keys k ON k.ticker_id = t.id
		LEFT JOIN ticker_allowed_types a ON a.ticker_id = t.id
		WHERE t.id = ?
		GROUP BY t.id
	`, id).Scan(&row.ID, &row.Name, &row.Description, &row.KeyPrefix, &row.CreatedAt, &row.RevokedAt, &restrictedInt, &typesCSV)
	if err != nil {
		return entities.Ticker{}, mapErr(err)
	}
	row.TopicsRestricted = restrictedInt != 0
	row.AllowedTypes = parseAllowedTypes(typesCSV)
	allowedTopics, err := r.loadAllowedTopics(ctx, []string{row.ID})
	if err != nil {
		return entities.Ticker{}, err
	}
	row.AllowedTopics = allowedTopics[row.ID]
	return tickerToEntity(row), nil
}

func (r tickerRepo) List(ctx context.Context) ([]entities.Ticker, error) {
	rows, err := r.q.QueryContext(ctx, `
		SELECT t.id, t.name, t.description, k.key_prefix, t.created_at, COALESCE(t.revoked_at,''), t.topics_restricted, COALESCE(GROUP_CONCAT(a.tick_type), '')
		FROM tickers t
		JOIN ticker_keys k ON k.ticker_id = t.id
		LEFT JOIN ticker_allowed_types a ON a.ticker_id = t.id
		GROUP BY t.id
		ORDER BY t.created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	var tickerRows []tickerRow
	var ids []string
	for rows.Next() {
		var row tickerRow
		var typesCSV string
		var restrictedInt int
		if err := rows.Scan(&row.ID, &row.Name, &row.Description, &row.KeyPrefix, &row.CreatedAt, &row.RevokedAt, &restrictedInt, &typesCSV); err != nil {
			rows.Close()
			return nil, err
		}
		row.TopicsRestricted = restrictedInt != 0
		row.AllowedTypes = parseAllowedTypes(typesCSV)
		tickerRows = append(tickerRows, row)
		ids = append(ids, row.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	allowedByTicker, err := r.loadAllowedTopics(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]entities.Ticker, len(tickerRows))
	for i, row := range tickerRows {
		row.AllowedTopics = allowedByTicker[row.ID]
		out[i] = tickerToEntity(row)
	}
	return out, nil
}

func (r tickerRepo) UpdateTopics(ctx context.Context, id string, restricted bool, allowedTopics []string) (entities.Ticker, error) {
	restrictedInt := 0
	if restricted {
		restrictedInt = 1
	}
	res, err := r.q.ExecContext(ctx, `UPDATE tickers SET topics_restricted=? WHERE id=?`, restrictedInt, id)
	if err != nil {
		return entities.Ticker{}, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return entities.Ticker{}, err
	}
	if count == 0 {
		return entities.Ticker{}, entities.ErrNotFound
	}
	if _, err := r.q.ExecContext(ctx, `DELETE FROM ticker_allowed_topics WHERE ticker_id=?`, id); err != nil {
		return entities.Ticker{}, err
	}
	for _, topicName := range allowedTopics {
		if _, err := r.q.ExecContext(ctx, `INSERT INTO ticker_allowed_topics(ticker_id,topic_name_lower) VALUES(?,?)`, id, strings.ToLower(topicName)); err != nil {
			return entities.Ticker{}, err
		}
	}
	return r.FindByID(ctx, id)
}

func (r tickerRepo) loadAllowedTopics(ctx context.Context, tickerIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(tickerIDs))
	if len(tickerIDs) == 0 {
		return out, nil
	}
	for start := 0; start < len(tickerIDs); start += batchChunkSize {
		end := min(start+batchChunkSize, len(tickerIDs))
		chunk := tickerIDs[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := r.q.QueryContext(ctx, `
			SELECT tat.ticker_id, tp.name
			FROM ticker_allowed_topics tat
			JOIN topics tp ON tp.name_lower = tat.topic_name_lower
			WHERE tat.ticker_id IN `+placeholders(len(chunk))+`
			ORDER BY tp.name_lower ASC, tp.name ASC
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var tickerID, topicName string
			if err := rows.Scan(&tickerID, &topicName); err != nil {
				rows.Close()
				return nil, err
			}
			out[tickerID] = append(out[tickerID], topicName)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

func (r tickerRepo) Revoke(ctx context.Context, id string, now time.Time) (bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE tickers SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, stamp(now), id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func parseAllowedTypes(csv string) []string {
	if csv == "" {
		return []string{}
	}
	parts := strings.Split(csv, ",")
	slices.Sort(parts)
	return parts
}
