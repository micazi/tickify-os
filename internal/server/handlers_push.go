package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

type relayCheckResponse struct {
	At          string   `json:"at"`
	Status      string   `json:"status" enum:"ok,rejected,unreachable,rate_limited"`
	Detail      string   `json:"detail,omitempty"`
	KeyName     string   `json:"key_name,omitempty"`
	Platforms   []string `json:"platforms"`
	Plan        string   `json:"plan,omitempty"`
	MonthlyCap  *int64   `json:"monthly_cap,omitempty"`
	UsedInMonth int64    `json:"used_this_month"`
}

type pushRelayResponse struct {
	Configured bool                `json:"configured"`
	KeyPrefix  string              `json:"key_prefix,omitempty"`
	RelayURL   string              `json:"relay_url"`
	Check      *relayCheckResponse `json:"check,omitempty"`
	Devices    struct {
		Total     int `json:"total"`
		Encrypted int `json:"encrypted"`
		Ready     int `json:"ready"`
		Waiting   int `json:"waiting"`
	} `json:"devices"`
}

func pushRelayFromEntity(st entities.PushRelayStatus) pushRelayResponse {
	out := pushRelayResponse{Configured: st.Configured, KeyPrefix: st.KeyPrefix, RelayURL: st.RelayURL}
	if st.Configured && st.Check.Status != entities.RelayCheckNone {
		platforms := st.Check.Platforms
		if platforms == nil {
			platforms = []string{}
		}
		out.Check = &relayCheckResponse{
			At:          time.Unix(st.Check.At, 0).UTC().Format(time.RFC3339),
			Status:      string(st.Check.Status),
			Detail:      st.Check.Detail,
			KeyName:     st.Check.KeyName,
			Platforms:   platforms,
			Plan:        st.Check.Plan,
			MonthlyCap:  st.Check.MonthlyCap,
			UsedInMonth: st.Check.UsedInMonth,
		}
	}
	out.Devices.Total = st.DevicesTotal
	out.Devices.Encrypted = st.DevicesEncrypt
	out.Devices.Ready = st.DevicesReady
	out.Devices.Waiting = st.DevicesWaiting
	return out
}

type pushRelayOutput struct{ Body pushRelayResponse }

type saveRelayKeyInput struct {
	Session string `cookie:"tickify_session"`
	Body    struct {
		Key string `json:"key"`
	}
}

type devicePushInput struct {
	Authorization string `header:"Authorization" hidden:"true"`
	Body          struct {
		Env   string `json:"env" enum:"fcm,apns-sandbox,apns-production"`
		Token string `json:"token"`
	}
}

func (s *Server) mapPushError(op string, err error, fallback string) error {
	var limited entities.RelayRateLimitError
	switch {
	case errors.Is(err, entities.ErrRelayNotConfigured):
		return huma.Error409Conflict("Push relay is not set up")
	case errors.Is(err, entities.ErrRelayRejected):
		return huma.Error502BadGateway("The push relay rejected the key")
	case errors.As(err, &limited):
		return huma.Error429TooManyRequests("The push relay rate limit was reached")
	case errors.Is(err, entities.ErrRelayUnreachable):
		return huma.Error502BadGateway("The push relay is unreachable")
	}
	return s.mapError(op, err, fallback)
}

func (s *Server) registerPushRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "admin-push-relay",
		Method:      http.MethodGet,
		Path:        "/api/v1/admin/push-relay",
		Summary:     "Read the push relay setup and device readiness",
	}, func(ctx context.Context, in *adminInput) (*pushRelayOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		st, err := uc.Push.Status(ctx)
		if err != nil {
			return nil, s.mapPushError("admin-push-relay", err, "could not load push relay status")
		}
		return &pushRelayOutput{Body: pushRelayFromEntity(st)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:  "save-push-relay-key",
		Method:       http.MethodPut,
		Path:         "/api/v1/admin/push-relay",
		Summary:      "Save the push relay key and test the connection",
		MaxBodyBytes: maxDeviceBodyBytes,
	}, func(ctx context.Context, in *saveRelayKeyInput) (*pushRelayOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		st, err := uc.Push.SaveRelayKey(ctx, in.Body.Key)
		if err != nil {
			return nil, s.mapPushError("save-push-relay-key", err, "could not save the relay key")
		}
		s.logger.Info(logging.CategorySecurity, "push relay key saved",
			slog.String("key_prefix", st.KeyPrefix),
			slog.String("check", string(st.Check.Status)),
		)
		return &pushRelayOutput{Body: pushRelayFromEntity(st)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "remove-push-relay-key",
		Method:        http.MethodDelete,
		Path:          "/api/v1/admin/push-relay",
		Summary:       "Remove the push relay key and stop relay pushes",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *adminInput) (*struct{}, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		if err := uc.Push.RemoveRelayKey(ctx); err != nil {
			return nil, s.mapPushError("remove-push-relay-key", err, "could not remove the relay key")
		}
		s.logger.Info(logging.CategorySecurity, "push relay key removed")
		return &struct{}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "test-push-relay",
		Method:      http.MethodPost,
		Path:        "/api/v1/admin/push-relay/test",
		Summary:     "Test the push relay connection",
	}, func(ctx context.Context, in *adminInput) (*pushRelayOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		st, err := uc.Push.TestConnection(ctx)
		if err != nil {
			return nil, s.mapPushError("test-push-relay", err, "could not test the relay")
		}
		return &pushRelayOutput{Body: pushRelayFromEntity(st)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "device-test-push",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/devices/{id}/test-push",
		Summary:       "Send an encrypted test push to one device",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *deviceIDInput) (*actionOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		if err := uc.Push.SendTestPush(ctx, in.ID); err != nil {
			if errors.Is(err, entities.ErrNotFound) {
				return nil, huma.Error404NotFound("Device not found")
			}
			return nil, s.mapPushError("device-test-push", err, "could not send a test push")
		}
		out := &actionOutput{}
		out.Body.Done = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:  "device-push-register",
		Method:       http.MethodPut,
		Path:         "/api/v1/devices/me/push",
		Summary:      "Register this device's push token",
		MaxBodyBytes: maxDeviceBodyBytes,
	}, func(ctx context.Context, in *devicePushInput) (*deviceOutput, error) {
		uc := useCases(ctx)
		principal, err := s.requireDeviceAuth(ctx, in.Authorization)
		if err != nil {
			return nil, err
		}
		dev, err := uc.Push.RegisterDeviceToken(ctx, principal.DeviceID, in.Body.Env, in.Body.Token)
		if err != nil {
			return nil, s.mapPushError("device-push-register", err, "could not register push token")
		}
		s.logger.Info(logging.CategorySecurity, "device push token registered",
			slog.String("device_id", dev.ID), slog.String("env", string(dev.PushEnv)))
		return &deviceOutput{Body: deviceFromEntity(dev)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "device-push-clear",
		Method:        http.MethodDelete,
		Path:          "/api/v1/devices/me/push",
		Summary:       "Remove this device's push token",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *deviceAuthInput) (*struct{}, error) {
		uc := useCases(ctx)
		principal, err := s.requireDeviceAuth(ctx, in.Authorization)
		if err != nil {
			return nil, err
		}
		if err := uc.Push.ClearDeviceToken(ctx, principal.DeviceID); err != nil {
			return nil, s.mapPushError("device-push-clear", err, "could not remove push token")
		}
		return &struct{}{}, nil
	})
}
