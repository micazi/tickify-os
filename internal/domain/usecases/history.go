package usecases

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

const (
	historySelectionLimit    = 1000
	historyConfirmationLimit = 1024
	historyPreviewVersion    = 1
)

type historyConfirmation struct {
	Version      int    `json:"v"`
	Selector     string `json:"s"`
	Watermark    int64  `json:"w"`
	FailedCutoff string `json:"f"`
	Count        int64  `json:"n"`
	Digest       string `json:"d"`
}

func (uc *FeedUseCases) PreviewHistory(ctx context.Context, selection entities.HistorySelection) (entities.HistoryPreview, error) {
	if err := validateHistorySelection(&selection); err != nil {
		return entities.HistoryPreview{}, err
	}
	var preview entities.HistoryPreview
	err := uc.txRunner.Read(ctx, func(tx ports.ReadTx) error {
		query, selector, err := resolveHistorySelection(ctx, tx, selection)
		if err != nil {
			return err
		}
		query.Watermark, err = tx.Feed().HistoryWatermark(ctx)
		if err != nil {
			return err
		}
		query.FailedCutoff = uc.historyFailedCutoff()
		fingerprint, err := tx.Feed().HistoryFingerprint(ctx, query)
		if err != nil {
			return err
		}
		if !selection.All && fingerprint.Count != int64(len(selection.IDs)) {
			return entities.Conflict("some selected ticks are no longer in history")
		}
		preview.Count = fingerprint.Count
		if preview.Count == 0 {
			return nil
		}
		preview.Confirmation, err = uc.signHistoryConfirmation(historyConfirmation{
			Version: historyPreviewVersion, Selector: selector, Watermark: query.Watermark,
			FailedCutoff: query.FailedCutoff, Count: fingerprint.Count, Digest: fingerprint.Digest,
		})
		return err
	})
	return preview, err
}

func (uc *FeedUseCases) DeleteHistory(ctx context.Context, selection entities.HistorySelection, token string) (entities.HistoryDeletion, error) {
	if err := validateHistorySelection(&selection); err != nil {
		return entities.HistoryDeletion{}, err
	}
	confirmed, err := uc.verifyHistoryConfirmation(token)
	if err != nil {
		return entities.HistoryDeletion{}, err
	}
	var result entities.HistoryDeletion
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		query, selector, err := resolveHistorySelection(ctx, tx, selection)
		if err != nil {
			return err
		}
		if selector != confirmed.Selector {
			return entities.Conflict("history selection changed")
		}
		query.Watermark = confirmed.Watermark
		// Earlier cutoffs require the failure to be old enough under both clocks.
		query.FailedCutoff = min(confirmed.FailedCutoff, uc.historyFailedCutoff())
		fingerprint, err := tx.Feed().HistoryFingerprint(ctx, query)
		if err != nil {
			return err
		}
		if fingerprint.Count != confirmed.Count || fingerprint.Digest != confirmed.Digest {
			return entities.Conflict("history selection changed")
		}
		revision, err := tx.HistoryWriter().HideHistory(ctx, query, fingerprint.Count)
		if err != nil {
			return err
		}
		result = entities.HistoryDeletion{Count: fingerprint.Count, Revision: revision}
		return nil
	})
	if err != nil {
		return entities.HistoryDeletion{}, err
	}
	if uc.historyPublisher != nil {
		uc.historyPublisher.PublishHistoryRevision(result.Revision)
	}
	return result, nil
}

func (uc *FeedUseCases) historyFailedCutoff() string {
	return uc.clock().Add(-time.Hour).UTC().Format(entities.FeedTimeLayout)
}

func validateHistorySelection(selection *entities.HistorySelection) error {
	p := selection.Params
	if p.Limit != 0 || p.Cursor != "" || p.ActiveOnly {
		return entities.InvalidInput("history selection cannot be paginated")
	}
	if selection.All {
		if selection.IDs != nil || selection.FilterKey == "" || len(selection.FilterKey) > 64 {
			return entities.InvalidInput("all history requires a filter key and no tick IDs")
		}
		if len(selection.ExcludeIDs) > historySelectionLimit {
			return entities.InvalidInput("exclude up to 1000 tick IDs")
		}
		if selection.ExcludeIDs != nil {
			excluded, err := normalizeHistoryIDs(selection.ExcludeIDs)
			if err != nil {
				return err
			}
			selection.ExcludeIDs = excluded
		}
		return nil
	}
	if selection.ExcludeIDs != nil || selection.FilterKey != "" || p.From != "" || p.To != "" || p.Topics != nil || p.Tickers != nil || p.Types != nil ||
		len(selection.IDs) == 0 || len(selection.IDs) > historySelectionLimit {
		return entities.InvalidInput("select up to 1000 tick IDs or all matching history")
	}
	ids, err := normalizeHistoryIDs(selection.IDs)
	if err != nil {
		return err
	}
	selection.IDs = ids
	return nil
}

func normalizeHistoryIDs(values []string) ([]string, error) {
	for _, id := range values {
		if id == "" || len(id) > 64 {
			return nil, entities.InvalidInput("invalid history tick ID")
		}
	}
	ids := slices.Clone(values)
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func historyIDsDigest(ids []string) (string, error) {
	raw, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func resolveHistorySelection(ctx context.Context, tx ports.ReadTx, selection entities.HistorySelection) (entities.HistoryCandidates, string, error) {
	if !selection.All {
		digest, err := historyIDsDigest(selection.IDs)
		if err != nil {
			return entities.HistoryCandidates{}, "", err
		}
		return entities.HistoryCandidates{IDs: selection.IDs}, "ids:" + digest, nil
	}
	location := time.UTC
	if selection.Params.From != "" || selection.Params.To != "" {
		account, err := tx.Admin().GetAccount(ctx)
		if err != nil {
			return entities.HistoryCandidates{}, "", err
		}
		if account.TimeZone != "" {
			location, err = time.LoadLocation(account.TimeZone)
			if err != nil {
				return entities.HistoryCandidates{}, "", err
			}
		}
	}
	query, err := BuildFeedQuery(selection.Params, location)
	if err != nil {
		return entities.HistoryCandidates{}, "", err
	}
	if query.FilterKey != selection.FilterKey {
		return entities.HistoryCandidates{}, "", entities.Conflict("history filters changed")
	}
	selector := "all:" + query.FilterKey
	if len(selection.ExcludeIDs) > 0 {
		digest, err := historyIDsDigest(selection.ExcludeIDs)
		if err != nil {
			return entities.HistoryCandidates{}, "", err
		}
		selector += ":except:" + digest
	}
	return entities.HistoryCandidates{Filters: query.Filters, ExcludeIDs: selection.ExcludeIDs}, selector, nil
}

func (uc *FeedUseCases) historyMAC(encoded string) []byte {
	mac := hmac.New(sha256.New, []byte(uc.secretKey))
	mac.Write([]byte("tickify.history.confirmation\x00"))
	mac.Write([]byte(encoded))
	return mac.Sum(nil)
}

func (uc *FeedUseCases) signHistoryConfirmation(confirmation historyConfirmation) (string, error) {
	raw, err := json.Marshal(confirmation)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(uc.historyMAC(encoded)), nil
}

func (uc *FeedUseCases) verifyHistoryConfirmation(token string) (historyConfirmation, error) {
	invalid := entities.InvalidInput("invalid history confirmation")
	var confirmation historyConfirmation
	if len(token) > historyConfirmationLimit {
		return confirmation, invalid
	}
	encoded, signature, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(signature), []byte(base64.RawURLEncoding.EncodeToString(uc.historyMAC(encoded)))) {
		return confirmation, invalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || json.Unmarshal(raw, &confirmation) != nil ||
		confirmation.Version != historyPreviewVersion || confirmation.Count < 1 {
		return historyConfirmation{}, invalid
	}
	return confirmation, nil
}
