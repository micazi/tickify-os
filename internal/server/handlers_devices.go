package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/core/config"
	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

const maxDeviceBodyBytes = 8 * 1024

type deviceListOutput struct {
	Body struct {
		Devices []deviceResponse `json:"devices"`
	}
}

type createPairingInput struct {
	Session string `cookie:"tickify_session"`
	Body    struct {
		Password string `json:"password"`
	}
}

type createPairingOutput struct {
	Body struct {
		ID               string `json:"id"`
		Code             string `json:"code"`
		ExpiresAt        string `json:"expires_at"`
		ExpiresInSeconds int64  `json:"expires_in_seconds"`
		ServerURL        string `json:"server_url"`
		ServerTitle      string `json:"server_title,omitempty"`
	}
}

type pairingIDInput struct {
	Session string `cookie:"tickify_session"`
	ID      string `path:"id"`
}

type pairingStatusOutput struct {
	Body struct {
		ID        string          `json:"id"`
		Status    string          `json:"status" enum:"pending,paired,expired"`
		ExpiresAt string          `json:"expires_at"`
		Device    *deviceResponse `json:"device,omitempty"`
	}
}

type renameDeviceInput struct {
	Session string `cookie:"tickify_session"`
	ID      string `path:"id"`
	Body    struct {
		Name string `json:"name"`
	}
}

type deviceOutput struct {
	Body deviceResponse
}

type deviceIDInput struct {
	Session string `cookie:"tickify_session"`
	ID      string `path:"id"`
}

type pairDeviceInput struct {
	Body struct {
		Code            string `json:"code"`
		DeviceName      string `json:"device_name,omitempty"`
		Platform        string `json:"platform,omitempty"`
		PlatformVersion string `json:"platform_version,omitempty"`
		AppVersion      string `json:"app_version,omitempty"`
	}
}

type deviceServerInfo struct {
	TimeZone string `json:"time_zone"`
	Title    string `json:"title,omitempty"`
	// Version is the running Tickify OS build (e.g. "1.2.0", or "dev"),
	// shown in the mobile app's Settings.
	Version string `json:"version"`
}

type pairDeviceOutput struct {
	Body struct {
		Device deviceResponse   `json:"device"`
		Token  string           `json:"token"`
		Server deviceServerInfo `json:"server"`
	}
}

type deviceAuthInput struct {
	Authorization string `header:"Authorization" hidden:"true"`
}

type deviceMeOutput struct {
	Body struct {
		Device deviceResponse   `json:"device"`
		Server deviceServerInfo `json:"server"`
	}
}

func (s *Server) registerDeviceRoutes(api huma.API) {
	uc := s.config.UseCases

	huma.Register(api, huma.Operation{
		OperationID: "admin-devices",
		Method:      http.MethodGet,
		Path:        "/api/v1/admin/devices",
		Summary:     "List connected mobile devices",
	}, func(ctx context.Context, in *adminInput) (*deviceListOutput, error) {
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		devices, err := uc.Devices.ListDevices(ctx)
		if err != nil {
			return nil, s.mapError("admin-devices", err, "could not load devices")
		}
		out := &deviceListOutput{}
		out.Body.Devices = make([]deviceResponse, len(devices))
		for i, dev := range devices {
			out.Body.Devices[i] = deviceFromEntity(dev)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-device-pairing",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/devices/pairings",
		Summary:       "Create a one-time mobile device pairing code",
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  maxDeviceBodyBytes,
	}, func(ctx context.Context, in *createPairingInput) (*createPairingOutput, error) {
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		created, err := uc.Devices.CreatePairing(ctx, in.Body.Password)
		if errors.Is(err, entities.ErrInvalidCredentials) {
			s.logger.Warn(logging.CategorySecurity, "device pairing creation rejected")
			return nil, huma.Error401Unauthorized("current password is incorrect")
		}
		if err != nil {
			return nil, s.mapError("create-device-pairing", err, "could not create pairing code")
		}
		s.logger.Info(logging.CategorySecurity, "device pairing created", slog.String("pairing_id", created.ID))
		out := &createPairingOutput{}
		out.Body.ID = created.ID
		out.Body.Code = created.Code
		out.Body.ExpiresAt = created.ExpiresAt
		out.Body.ExpiresInSeconds = created.ExpiresInSeconds
		out.Body.ServerURL = requestOrigin(ctx)
		out.Body.ServerTitle = s.config.ServerTitle
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-device-pairing",
		Method:      http.MethodGet,
		Path:        "/api/v1/admin/devices/pairings/{id}",
		Summary:     "Check mobile device pairing status",
	}, func(ctx context.Context, in *pairingIDInput) (*pairingStatusOutput, error) {
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		status, found, err := uc.Devices.GetPairingStatus(ctx, in.ID)
		if err != nil {
			return nil, s.mapError("get-device-pairing", err, "could not check pairing status")
		}
		if !found {
			return nil, huma.Error404NotFound("Pairing not found")
		}
		out := &pairingStatusOutput{}
		out.Body.ID = status.ID
		out.Body.Status = string(status.Status)
		out.Body.ExpiresAt = status.ExpiresAt
		if status.Device != nil {
			dev := deviceFromEntity(*status.Device)
			out.Body.Device = &dev
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "cancel-device-pairing",
		Method:        http.MethodDelete,
		Path:          "/api/v1/admin/devices/pairings/{id}",
		Summary:       "Cancel a pending mobile device pairing",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *pairingIDInput) (*struct{}, error) {
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		existed, err := uc.Devices.CancelPairing(ctx, in.ID)
		if err != nil {
			return nil, s.mapError("cancel-device-pairing", err, "could not cancel pairing")
		}
		if !existed {
			return nil, huma.Error404NotFound("Pairing not found")
		}
		s.logger.Info(logging.CategorySecurity, "device pairing cancelled", slog.String("pairing_id", in.ID))
		return &struct{}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:  "rename-device",
		Method:       http.MethodPatch,
		Path:         "/api/v1/admin/devices/{id}",
		Summary:      "Rename a connected mobile device",
		MaxBodyBytes: maxDeviceBodyBytes,
	}, func(ctx context.Context, in *renameDeviceInput) (*deviceOutput, error) {
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		updated, found, err := uc.Devices.RenameDevice(ctx, in.ID, in.Body.Name)
		if err != nil {
			return nil, s.mapError("rename-device", err, "could not rename device")
		}
		if !found {
			return nil, huma.Error404NotFound("Device not found")
		}
		s.logger.Info(logging.CategorySecurity, "connected device renamed", slog.String("device_id", updated.ID))
		return &deviceOutput{Body: deviceFromEntity(updated)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "revoke-device",
		Method:        http.MethodDelete,
		Path:          "/api/v1/admin/devices/{id}",
		Summary:       "Disconnect a connected mobile device",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *deviceIDInput) (*struct{}, error) {
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		found, err := uc.Devices.RevokeDevice(ctx, in.ID)
		if err != nil {
			return nil, s.mapError("revoke-device", err, "could not disconnect device")
		}
		if !found {
			return nil, huma.Error404NotFound("Device not found")
		}
		s.logger.Info(logging.CategorySecurity, "connected device revoked", slog.String("device_id", in.ID))
		return &struct{}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "revoke-all-devices",
		Method:      http.MethodPost,
		Path:        "/api/v1/admin/devices/revoke-all",
		Summary:     "Disconnect all connected mobile devices",
	}, func(ctx context.Context, in *adminInput) (*actionOutput, error) {
		if _, err := s.requireSession(ctx, in.Session); err != nil {
			return nil, err
		}
		if err := uc.Devices.RevokeAllDevices(ctx); err != nil {
			return nil, s.mapError("revoke-all-devices", err, "could not disconnect devices")
		}
		s.logger.Info(logging.CategorySecurity, "all connected devices revoked")
		out := &actionOutput{}
		out.Body.Done = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "pair-device",
		Method:        http.MethodPost,
		Path:          "/api/v1/devices/pair",
		Summary:       "Exchange a one-time pairing code for a device token",
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  maxDeviceBodyBytes,
	}, func(ctx context.Context, in *pairDeviceInput) (*pairDeviceOutput, error) {
		res, err := uc.Devices.PairDevice(ctx, entities.PairDeviceInput{
			Code:            in.Body.Code,
			DeviceName:      in.Body.DeviceName,
			Platform:        in.Body.Platform,
			PlatformVersion: in.Body.PlatformVersion,
			AppVersion:      in.Body.AppVersion,
		})
		if err != nil {
			return nil, s.mapError("pair-device", err, "could not pair device")
		}
		s.logger.Info(logging.CategorySecurity, "device paired",
			slog.String("device_id", res.Device.ID),
			slog.String("platform", string(res.Device.Platform)),
			slog.String("token_prefix", res.Device.TokenPrefix),
		)
		out := &pairDeviceOutput{}
		out.Body.Device = deviceFromEntity(res.Device)
		out.Body.Token = res.Token
		out.Body.Server = deviceServerInfo{TimeZone: res.ServerTimeZone, Title: s.config.ServerTitle, Version: config.Version()}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "device-me",
		Method:      http.MethodGet,
		Path:        "/api/v1/devices/me",
		Summary:     "Read the authenticated mobile device summary",
	}, func(ctx context.Context, in *deviceAuthInput) (*deviceMeOutput, error) {
		principal, err := s.requireDeviceAuth(ctx, in.Authorization)
		if err != nil {
			return nil, err
		}
		summary, found, err := uc.Devices.CurrentDevice(ctx, principal.DeviceID)
		if err != nil {
			return nil, s.mapError("device-me", err, "could not load device")
		}
		if !found {
			return nil, huma.Error401Unauthorized(entities.ErrInvalidDeviceToken.Error())
		}
		out := &deviceMeOutput{}
		out.Body.Device = deviceFromEntity(summary.Device)
		out.Body.Server = deviceServerInfo{TimeZone: summary.ServerTimeZone, Title: s.config.ServerTitle, Version: config.Version()}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "device-disconnect-self",
		Method:        http.MethodDelete,
		Path:          "/api/v1/devices/me",
		Summary:       "Disconnect the authenticated mobile device",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *deviceAuthInput) (*struct{}, error) {
		principal, err := s.requireDeviceAuth(ctx, in.Authorization)
		if err != nil {
			return nil, err
		}
		if err := uc.Devices.DisconnectSelf(ctx, principal.DeviceID); err != nil {
			return nil, s.mapError("device-disconnect-self", err, "could not disconnect device")
		}
		s.logger.Info(logging.CategorySecurity, "connected device self-disconnected", slog.String("device_id", principal.DeviceID))
		return &struct{}{}, nil
	})
}
