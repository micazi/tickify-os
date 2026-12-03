package sqlite

import (
	"context"
	"errors"
	"strings"

	"github.com/micazi/tickify-os/internal/domain/entities"
	sqliteDriver "modernc.org/sqlite"
)

type topicRepo struct{ q queryer }

func (r topicRepo) Insert(ctx context.Context, topic entities.Topic) (entities.Topic, error) {
	lower := strings.ToLower(topic.Name)
	_, err := r.q.ExecContext(ctx,
		`INSERT INTO topics(name_lower, name, description, created_at) VALUES(?, ?, ?, ?)`,
		lower, topic.Name, topic.Description, topic.CreatedAt,
	)
	if err != nil {
		var coded *sqliteDriver.Error
		if errors.As(err, &coded) && (coded.Code() == 1555 || coded.Code() == 2067 || coded.Code()&0xff == 19) {
			return entities.Topic{}, entities.Conflict("topic already exists")
		}
		return entities.Topic{}, err
	}
	return topic, nil
}

func (r topicRepo) List(ctx context.Context) ([]entities.Topic, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT name, description, created_at FROM topics ORDER BY name_lower ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []entities.Topic{}
	for rows.Next() {
		var topic entities.Topic
		if err := rows.Scan(&topic.Name, &topic.Description, &topic.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, topic)
	}
	return out, rows.Err()
}

func (r topicRepo) Delete(ctx context.Context, name string) (bool, error) {
	lower := strings.ToLower(strings.TrimSpace(name))
	result, err := r.q.ExecContext(ctx, `DELETE FROM topics WHERE name_lower = ?`, lower)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (r topicRepo) FindByNames(ctx context.Context, names []string) ([]entities.Topic, error) {
	if len(names) == 0 {
		return []entities.Topic{}, nil
	}
	seen := make(map[string]bool, len(names))
	lowers := make([]string, 0, len(names))
	for _, name := range names {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower != "" && !seen[lower] {
			seen[lower] = true
			lowers = append(lowers, lower)
		}
	}
	if len(lowers) == 0 {
		return []entities.Topic{}, nil
	}
	out := make([]entities.Topic, 0, len(lowers))
	for start := 0; start < len(lowers); start += batchChunkSize {
		end := min(start+batchChunkSize, len(lowers))
		chunk := lowers[start:end]
		args := make([]any, len(chunk))
		for i, lower := range chunk {
			args[i] = lower
		}
		rows, err := r.q.QueryContext(ctx,
			`SELECT name, description, created_at FROM topics WHERE name_lower IN `+placeholders(len(chunk))+` ORDER BY name_lower ASC, name ASC`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var topic entities.Topic
			if err := rows.Scan(&topic.Name, &topic.Description, &topic.CreatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, topic)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}
