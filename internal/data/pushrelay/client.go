// Package pushrelay is the only outbound network client in tickify-os. It is opt-in and
// talks to a push relay (docs/API.md, "Push relay"), and only ever sends sealed-v1 ciphertext.
package pushrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

const maxResponseBytes = 64 * 1024

// Client calls the relay's /v1/ping and /v1/push endpoints.
type Client struct {
	http      *http.Client
	userAgent string
}

var _ ports.PushGateway = (*Client)(nil)

// New builds a relay client with a short timeout and no redirects.
func New(version string) *Client {
	return &Client{
		http: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		userAgent: "tickify-os/" + version,
	}
}

type pingResponse struct {
	OK  bool `json:"ok"`
	Key struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"key"`
	Platforms []string  `json:"platforms"`
	Plan      *planJSON `json:"plan"`
}

type planJSON struct {
	Name          string `json:"name"`
	MonthlyCap    *int64 `json:"monthly_cap"`
	UsedThisMonth int64  `json:"used_this_month"`
	ResetsAt      string `json:"resets_at"`
}

func (p planJSON) usage() entities.RelayUsage {
	u := entities.RelayUsage{Plan: p.Name, MonthlyCap: p.MonthlyCap, UsedInMonth: p.UsedThisMonth}
	if t, err := time.Parse(time.RFC3339, p.ResetsAt); err == nil {
		u.ResetsAt = t.Unix()
	}
	return u
}

type pushTarget struct {
	Platform string `json:"platform"`
	Env      string `json:"env"`
	Token    string `json:"token"`
	Sealed   string `json:"sealed"`
}

type pushRequest struct {
	Targets     []pushTarget `json:"targets"`
	Urgent      bool         `json:"urgent"`
	CollapseKey string       `json:"collapse_key,omitempty"`
	TTLSeconds  int          `json:"ttl_seconds,omitempty"`
}

type pushResponse struct {
	Results []struct {
		Status     string `json:"status"`
		RetryAfter int    `json:"retry_after"`
		Error      string `json:"error"`
	} `json:"results"`
	Plan *planJSON `json:"plan"`
}

func (c *Client) do(ctx context.Context, cfg ports.RelayConfig, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, cfg.URL+path, reader)
	if err != nil {
		return fmt.Errorf("%w: %w", entities.ErrRelayUnreachable, err)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("Tickify-Instance", cfg.InstanceID)
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", entities.ErrRelayUnreachable, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("%w: %w", entities.ErrRelayUnreachable, err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return entities.ErrRelayRejected
	case resp.StatusCode == http.StatusTooManyRequests:
		retry, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return entities.RelayRateLimitError{RetryAfterSeconds: retry}
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%w: relay answered HTTP %d", entities.ErrRelayUnreachable, resp.StatusCode)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: invalid relay response: %w", entities.ErrRelayUnreachable, err)
	}
	return nil
}

// Ping checks that the relay is reachable and the key is valid.
func (c *Client) Ping(ctx context.Context, cfg ports.RelayConfig) (entities.RelayPingResult, error) {
	var out pingResponse
	if err := c.do(ctx, cfg, http.MethodGet, "/v1/ping", nil, &out); err != nil {
		return entities.RelayPingResult{}, err
	}
	if !out.OK {
		return entities.RelayPingResult{}, errors.Join(entities.ErrRelayUnreachable, errors.New("relay ping not ok"))
	}
	res := entities.RelayPingResult{KeyID: out.Key.ID, KeyName: out.Key.Name, Platforms: out.Platforms}
	if out.Plan != nil {
		u := out.Plan.usage()
		res.Plan, res.MonthlyCap, res.UsedInMonth, res.ResetsAt = u.Plan, u.MonthlyCap, u.UsedInMonth, u.ResetsAt
	}
	return res, nil
}

// Push sends sealed blobs; results come back in target order.
func (c *Client) Push(ctx context.Context, cfg ports.RelayConfig, req entities.RelayPushRequest) (entities.RelayPushResult, error) {
	body := pushRequest{Urgent: req.Urgent, CollapseKey: req.CollapseKey, TTLSeconds: req.TTLSeconds}
	for _, t := range req.Targets {
		body.Targets = append(body.Targets, pushTarget{Platform: t.Platform, Env: string(t.Env), Token: t.Token, Sealed: t.Sealed})
	}
	var out pushResponse
	if err := c.do(ctx, cfg, http.MethodPost, "/v1/push", body, &out); err != nil {
		return entities.RelayPushResult{}, err
	}
	res := entities.RelayPushResult{Targets: make([]entities.RelayTargetResult, len(out.Results))}
	for i, r := range out.Results {
		res.Targets[i] = entities.RelayTargetResult{Status: entities.RelayTargetStatus(r.Status), RetryAfter: r.RetryAfter, Error: r.Error}
	}
	if out.Plan != nil {
		u := out.Plan.usage()
		res.Usage = &u
	}
	return res, nil
}
