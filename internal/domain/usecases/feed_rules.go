package usecases

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

type dateRangePayload struct {
	From  string `json:"from,omitempty"`
	Until string `json:"until,omitempty"`
}

type filterPayload struct {
	Dates   []dateRangePayload
	Topics  []string
	Tickers []string
	Types   []entities.TickType
}

type cursorPayload struct {
	Created   string `json:"created"`
	ID        string `json:"id"`
	FilterKey string `json:"filter"`
}

func normalizeFilterValues[T ~string](values []T, maxCount, maxLength int, name string) ([]T, error) {
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) > maxCount {
		return nil, entities.InvalidInput("invalid " + name + " filter")
	}
	var result []T
	seen := make(map[T]bool, len(values))
	for _, value := range values {
		if utf8.RuneCountInString(string(value)) > maxLength {
			return nil, entities.InvalidInput("invalid " + name + " filter")
		}
		if !seen[value] {
			result = append(result, value)
			seen[value] = true
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}

func feedDayRanges(day time.Time, location *time.Location, lower bool) []entities.FeedDateRange {
	left := day.Add(-36 * time.Hour)
	right := day.Add(36 * time.Hour)
	var ranges []entities.FeedDateRange
	add := func(from, until string) {
		if from != "" && until != "" && from >= until {
			return
		}
		if last := len(ranges) - 1; last >= 0 && ranges[last].Until == from {
			ranges[last].Until = until
			return
		}
		ranges = append(ranges, entities.FeedDateRange{From: from, Until: until})
	}
	if !lower {
		add("", left.Format(entities.FeedTimeLayout))
	}
	for current := left; current.Before(right); {
		local := current.In(location)
		_, offset := local.Zone()
		_, zoneEnd := local.ZoneBounds()
		end := right
		if zoneEnd.After(current) && zoneEnd.Before(end) {
			end = zoneEnd.UTC()
		}
		boundary := day.Add(-time.Duration(offset) * time.Second)
		if lower {
			from := current
			if boundary.After(from) {
				from = boundary
			}
			add(from.Format(entities.FeedTimeLayout), end.Format(entities.FeedTimeLayout))
		} else {
			until := end
			if boundary.Before(until) {
				until = boundary
			}
			add(current.Format(entities.FeedTimeLayout), until.Format(entities.FeedTimeLayout))
		}
		current = end
	}
	if lower {
		add(right.Format(entities.FeedTimeLayout), "")
	}
	return ranges
}

func feedDates(from, to string, location *time.Location) ([]entities.FeedDateRange, error) {
	if from == "" && to == "" {
		return nil, nil
	}
	if from != "" && to != "" && from > to {
		return nil, entities.InvalidInput("feed start date must be on or before end date")
	}
	lower, upper := []entities.FeedDateRange{{}}, []entities.FeedDateRange{{}}
	if from != "" {
		day, err := time.Parse(time.DateOnly, from)
		if err != nil || day.Year() < 2 || day.Year() > 9998 || len(from) != len(time.DateOnly) {
			return nil, entities.InvalidInput("invalid feed start date")
		}
		lower = feedDayRanges(day, location, true)
	}
	if to != "" {
		day, err := time.Parse(time.DateOnly, to)
		if err != nil || day.Year() < 2 || day.Year() > 9998 || len(to) != len(time.DateOnly) {
			return nil, entities.InvalidInput("invalid feed end date")
		}
		upper = feedDayRanges(day.AddDate(0, 0, 1), location, false)
	}
	ranges := make([]entities.FeedDateRange, 0)
	for _, start := range lower {
		for _, end := range upper {
			r := entities.FeedDateRange{From: max(start.From, end.From), Until: start.Until}
			if r.Until == "" || (end.Until != "" && end.Until < r.Until) {
				r.Until = end.Until
			}
			if r.Until == "" || r.From < r.Until {
				ranges = append(ranges, r)
			}
		}
	}
	return ranges, nil
}

// BuildFeedQuery validates typed feed parameters and decodes any pagination cursor.
func BuildFeedQuery(params entities.FeedParams, location *time.Location) (entities.FeedQuery, error) {
	if location == nil {
		location = time.UTC
	}
	limit := params.Limit
	if limit == 0 {
		limit = 30
	}
	if limit < 1 || limit > 100 {
		return entities.FeedQuery{}, entities.InvalidInput("feed limit must be between 1 and 100")
	}
	q := entities.FeedQuery{Limit: limit, ActiveOnly: params.ActiveOnly, TimeZone: location.String()}
	var err error
	if q.Filters.Dates, err = feedDates(params.From, params.To, location); err != nil {
		return q, err
	}
	if q.Filters.Topics, err = NormalizeTopicFilterValues(params.Topics); err != nil {
		return q, err
	}
	if q.Filters.Tickers, err = normalizeFilterValues(params.Tickers, 50, 64, "tickers"); err != nil {
		return q, err
	}
	if q.Filters.Types, err = normalizeFilterValues(params.Types, 3, 12, "types"); err != nil {
		return q, err
	}
	if len(q.Filters.Types) > 0 && !entities.ValidTickerTypes(q.Filters.Types) {
		return q, entities.InvalidInput("invalid types filter")
	}
	var datesPayload []dateRangePayload
	if q.Filters.Dates != nil {
		datesPayload = make([]dateRangePayload, len(q.Filters.Dates))
		for i, d := range q.Filters.Dates {
			datesPayload[i] = dateRangePayload{From: d.From, Until: d.Until}
		}
	}
	rawFilters, err := json.Marshal(filterPayload{
		Dates:   datesPayload,
		Topics:  q.Filters.Topics,
		Tickers: q.Filters.Tickers,
		Types:   q.Filters.Types,
	})
	if err != nil {
		return q, err
	}
	hash := sha256.Sum256(rawFilters)
	q.FilterKey = base64.RawURLEncoding.EncodeToString(hash[:])
	if params.Cursor == "" {
		return q, nil
	}
	if q.ActiveOnly || len(params.Cursor) > 512 {
		return q, entities.InvalidInput("invalid feed cursor")
	}
	raw, err := base64.RawURLEncoding.DecodeString(params.Cursor)
	var cursor cursorPayload
	if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.ID == "" || len(cursor.ID) > 64 {
		return q, entities.InvalidInput("invalid feed cursor")
	}
	if _, err = time.Parse(entities.FeedTimeLayout, cursor.Created); err != nil {
		return q, entities.InvalidInput("invalid feed cursor")
	}
	if cursor.FilterKey != q.FilterKey {
		return q, entities.ErrFeedCursorFilter
	}
	q.Cursor = &entities.FeedPosition{Created: cursor.Created, ID: cursor.ID}
	return q, nil
}

// EncodeFeedCursor encodes a pagination cursor bound to filterKey.
func EncodeFeedCursor(filterKey string, position entities.FeedPosition) (string, error) {
	raw, err := json.Marshal(cursorPayload{
		Created:   position.Created,
		ID:        position.ID,
		FilterKey: filterKey,
	})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
