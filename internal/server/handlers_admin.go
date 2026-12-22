package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/micazi/tickify-os/internal/core/config"
	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

func (s *Server) cookieAttributes(ctx context.Context) http.Cookie {
	secure := requestSecure(ctx)
	sameSite := http.SameSiteLaxMode
	if secure && s.config.DisableEmbeddedDashboard {
		sameSite = http.SameSiteNoneMode
	}
	return http.Cookie{
		Name:     SessionCookieName,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: sameSite,
	}
}

func (s *Server) buildSessionCookie(ctx context.Context, token entities.SessionToken) http.Cookie {
	cookie := s.cookieAttributes(ctx)
	cookie.Value = token.Value
	cookie.Expires = token.Expires
	return cookie
}

type sessionInput struct {
	UserAgent string `header:"User-Agent"`
	Body      struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"code,omitempty"`
	}
}

type sessionOutput struct {
	Status    int
	SetCookie *http.Cookie `header:"Set-Cookie"`
	Body      struct {
		Authenticated bool `json:"authenticated"`
		Requires2FA   bool `json:"requires_2fa,omitempty"`
	}
}

type adminInput struct {
	UserAgent string `header:"User-Agent"`
	Session   string `cookie:"tickify_session"`
}

type accountOutput struct{ Body accountResponse }

type preferencesInput struct {
	Session string `cookie:"tickify_session"`
	Body    struct {
		Language  string `json:"language"`
		ThemeMode string `json:"theme_mode"`
		TimeZone  string `json:"time_zone"`
	}
}

type passwordInput struct {
	UserAgent string `header:"User-Agent"`
	Session   string `cookie:"tickify_session"`
	Body      struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
}

type passwordOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      struct {
		Changed bool `json:"changed"`
	}
}

type setupInput struct {
	Session string `cookie:"tickify_session"`
	Body    struct {
		Password string `json:"password"`
	}
}

type setupOutput struct {
	Body struct {
		Secret string `json:"secret"`
		URI    string `json:"uri"`
	}
}

type confirmInput struct {
	UserAgent string `header:"User-Agent"`
	Session   string `cookie:"tickify_session"`
	Body      struct {
		Code string `json:"code"`
	}
}

type recoveryOutput struct {
	SetCookie *http.Cookie `header:"Set-Cookie"`
	Body      struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
}

type disableInput struct {
	UserAgent string `header:"User-Agent"`
	Session   string `cookie:"tickify_session"`
	Body      struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
}

type actionOutput struct {
	SetCookie *http.Cookie `header:"Set-Cookie"`
	Body      struct {
		Done bool `json:"done"`
	}
}

type systemOutput struct {
	Body struct {
		PublicURL string `json:"public_url"`
		Version   string `json:"version"`
	}
}

type sessionsOutput struct {
	Body struct {
		Sessions []sessionResponse `json:"sessions"`
	}
}

type appearanceOutput struct{ Body appearanceResponse }

type colorInput struct {
	Session string `cookie:"tickify_session"`
	Body    struct {
		LightPrimary string `json:"light_primary"`
		DarkPrimary  string `json:"dark_primary"`
	}
}

type logoInput struct {
	Session string `cookie:"tickify_session"`
	Mode    string `path:"mode"`
	Body    struct {
		MIMEType string `json:"mime_type"`
		Data     string `json:"data"`
	}
}

type logoDeleteInput struct {
	Session string `cookie:"tickify_session"`
	Mode    string `path:"mode"`
}

func (s *Server) registerAdminRoutes(mux *recordingMux, api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "login", Method: http.MethodPost, Path: "/api/v1/session", Summary: "Sign in as administrator"}, func(ctx context.Context, input *sessionInput) (*sessionOutput, error) {
		uc := useCases(ctx)
		res, err := uc.Admin.Login(ctx, input.Body.Username, input.Body.Password, input.Body.Code, input.UserAgent)
		if err != nil {
			return nil, s.mapError("login", err, "could not verify credentials")
		}
		if res.Requires2FA {
			s.logger.Info(logging.CategorySecurity, "admin login requires second factor", slog.String("username", input.Body.Username))
			out := &sessionOutput{Status: http.StatusAccepted}
			out.Body.Requires2FA = true
			return out, nil
		}
		s.logger.Info(logging.CategorySecurity, "admin login succeeded", slog.String("username", input.Body.Username))
		cookie := s.buildSessionCookie(ctx, res.Token)
		out := &sessionOutput{Status: http.StatusOK, SetCookie: &cookie}
		out.Body.Authenticated = true
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "admin-account", Method: http.MethodGet, Path: "/api/v1/admin/account", Summary: "Get administrator account"}, func(ctx context.Context, input *adminInput) (*accountOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		account, err := uc.Admin.Account(ctx)
		if err != nil {
			s.logger.Error(logging.CategoryHTTP, "could not load admin account", slog.Any("error", err))
			return nil, huma.Error500InternalServerError("could not load account")
		}
		return &accountOutput{Body: accountFromEntity(account)}, nil
	})

	huma.Register(api, huma.Operation{OperationID: "admin-password", Method: http.MethodPut, Path: "/api/v1/admin/account/password", Summary: "Change administrator password"}, func(ctx context.Context, input *passwordInput) (*passwordOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		token, err := uc.Admin.ChangePassword(ctx, input.Body.CurrentPassword, input.Body.NewPassword, input.UserAgent)
		if errors.Is(err, entities.ErrInvalidCredentials) {
			s.logger.Warn(logging.CategorySecurity, "admin password change rejected")
			return nil, huma.Error401Unauthorized("current password is incorrect")
		}
		if err != nil {
			return nil, s.mapError("admin-password", err, "could not change password")
		}
		s.logger.Info(logging.CategorySecurity, "admin password changed")
		out := &passwordOutput{SetCookie: s.buildSessionCookie(ctx, token)}
		out.Body.Changed = true
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "admin-preferences", Method: http.MethodPut, Path: "/api/v1/admin/preferences", Summary: "Update administrator preferences"}, func(ctx context.Context, input *preferencesInput) (*accountOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		view, err := uc.Admin.UpdatePreferences(ctx, input.Body.Language, input.Body.ThemeMode, input.Body.TimeZone)
		if err != nil {
			return nil, s.mapError("admin-preferences", err, "could not save preferences")
		}
		return &accountOutput{Body: accountFromEntity(view)}, nil
	})

	huma.Register(api, huma.Operation{OperationID: "admin-system", Method: http.MethodGet, Path: "/api/v1/admin/system", Summary: "Read server configuration"}, func(ctx context.Context, input *adminInput) (*systemOutput, error) {
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		out := &systemOutput{}
		out.Body.PublicURL = requestOrigin(ctx)
		out.Body.Version = config.Version()
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "logout", Method: http.MethodPost, Path: "/api/v1/session/logout", Summary: "Sign out administrator"}, func(ctx context.Context, input *adminInput) (*actionOutput, error) {
		uc := useCases(ctx)
		principal, err := s.requireSession(ctx, input.Session)
		if err != nil {
			return nil, err
		}
		if err := uc.Admin.Logout(ctx, principal.TokenHash); err != nil {
			s.logger.Error(logging.CategoryHTTP, "could not sign out admin session", slog.Any("error", err))
			return nil, huma.Error500InternalServerError("could not sign out session")
		}
		s.logger.Info(logging.CategorySecurity, "admin signed out", slog.String("username", principal.Username))
		cookie := s.cookieAttributes(ctx)
		cookie.MaxAge = -1
		out := &actionOutput{SetCookie: &cookie}
		out.Body.Done = true
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "revoke-other-sessions", Method: http.MethodPost, Path: "/api/v1/admin/sessions/revoke-others", Summary: "Sign out other administrator sessions"}, func(ctx context.Context, input *adminInput) (*actionOutput, error) {
		uc := useCases(ctx)
		principal, err := s.requireSession(ctx, input.Session)
		if err != nil {
			return nil, err
		}
		if err := uc.Admin.RevokeOtherSessions(ctx, principal.TokenHash); err != nil {
			s.logger.Error(logging.CategoryHTTP, "could not revoke other admin sessions", slog.Any("error", err))
			return nil, huma.Error500InternalServerError("could not revoke sessions")
		}
		s.logger.Info(logging.CategorySecurity, "revoked other admin sessions", slog.String("username", principal.Username))
		out := &actionOutput{}
		out.Body.Done = true
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "admin-sessions", Method: http.MethodGet, Path: "/api/v1/admin/sessions", Summary: "List signed-in administrator sessions"}, func(ctx context.Context, input *adminInput) (*sessionsOutput, error) {
		uc := useCases(ctx)
		principal, err := s.requireSession(ctx, input.Session)
		if err != nil {
			return nil, err
		}
		sessions, err := uc.Admin.ActiveSessions(ctx, principal.TokenHash)
		if err != nil {
			s.logger.Error(logging.CategoryHTTP, "could not load admin sessions", slog.Any("error", err))
			return nil, huma.Error500InternalServerError("could not load sessions")
		}
		out := &sessionsOutput{}
		out.Body.Sessions = make([]sessionResponse, len(sessions))
		for i, sess := range sessions {
			out.Body.Sessions[i] = sessionResponse{
				UserAgent: sess.UserAgent,
				CreatedAt: sess.CreatedAt,
				ExpiresAt: sess.ExpiresAt,
				Current:   sess.Current,
			}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "totp-setup", Method: http.MethodPost, Path: "/api/v1/admin/2fa/setup", Summary: "Begin authenticator app setup"}, func(ctx context.Context, input *setupInput) (*setupOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		res, err := uc.Admin.BeginTOTPSetup(ctx, input.Body.Password)
		if errors.Is(err, entities.ErrInvalidCredentials) {
			s.logger.Warn(logging.CategorySecurity, "admin 2fa setup rejected")
			return nil, huma.Error401Unauthorized("current password is incorrect")
		}
		if err != nil {
			return nil, s.mapError("totp-setup", err, "could not start setup")
		}
		s.logger.Info(logging.CategorySecurity, "admin 2fa setup initiated")
		out := &setupOutput{}
		out.Body.Secret = res.Secret
		out.Body.URI = res.URI
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "totp-confirm", Method: http.MethodPost, Path: "/api/v1/admin/2fa/confirm", Summary: "Confirm authenticator app setup"}, func(ctx context.Context, input *confirmInput) (*recoveryOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		codes, token, err := uc.Admin.ConfirmTOTP(ctx, input.Body.Code, input.UserAgent)
		if err != nil {
			return nil, s.mapError("totp-confirm", err, "could not enable 2FA")
		}
		s.logger.Info(logging.CategorySecurity, "admin 2fa enabled")
		cookie := s.buildSessionCookie(ctx, token)
		out := &recoveryOutput{SetCookie: &cookie}
		out.Body.RecoveryCodes = codes
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "totp-disable", Method: http.MethodDelete, Path: "/api/v1/admin/2fa", Summary: "Disable authenticator app 2FA"}, func(ctx context.Context, input *disableInput) (*actionOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		token, err := uc.Admin.DisableTOTP(ctx, input.Body.Password, input.Body.Code, input.UserAgent)
		if err != nil {
			return nil, s.mapError("totp-disable", err, "could not disable 2FA")
		}
		s.logger.Info(logging.CategorySecurity, "admin 2fa disabled")
		cookie := s.buildSessionCookie(ctx, token)
		out := &actionOutput{SetCookie: &cookie}
		out.Body.Done = true
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "totp-recovery-codes", Method: http.MethodPost, Path: "/api/v1/admin/2fa/recovery-codes", Summary: "Regenerate 2FA recovery codes"}, func(ctx context.Context, input *disableInput) (*recoveryOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		codes, err := uc.Admin.RegenerateRecoveryCodes(ctx, input.Body.Password, input.Body.Code)
		if err != nil {
			return nil, s.mapError("totp-recovery-codes", err, "could not save recovery codes")
		}
		s.logger.Info(logging.CategorySecurity, "admin 2fa recovery codes regenerated")
		out := &recoveryOutput{}
		out.Body.RecoveryCodes = codes
		return out, nil
	})

	huma.Register(api, huma.Operation{OperationID: "public-appearance", Method: http.MethodGet, Path: "/api/v1/appearance", Summary: "Get public appearance settings"}, func(ctx context.Context, _ *struct{}) (*appearanceOutput, error) {
		uc := useCases(ctx)
		a, err := uc.Appearance.Get(ctx)
		if err != nil {
			s.logger.Error(logging.CategoryHTTP, "could not load appearance", slog.Any("error", err))
			return nil, huma.Error500InternalServerError("could not load appearance")
		}
		body := appearanceFromEntity(a)
		body.ServerTitle = runtimeFrom(ctx).ServerTitle
		return &appearanceOutput{Body: body}, nil
	})

	huma.Register(api, huma.Operation{OperationID: "set-appearance-colors", Method: http.MethodPut, Path: "/api/v1/admin/appearance/colors", Summary: "Set light and dark brand colors"}, func(ctx context.Context, input *colorInput) (*appearanceOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		a, err := uc.Appearance.SetColors(ctx, input.Body.LightPrimary, input.Body.DarkPrimary)
		if err != nil {
			return nil, s.mapError("set-appearance-colors", err, "could not save colors")
		}
		return &appearanceOutput{Body: appearanceFromEntity(a)}, nil
	})

	huma.Register(api, huma.Operation{OperationID: "upload-appearance-logo", Method: http.MethodPut, Path: "/api/v1/admin/appearance/logo/{mode}", Summary: "Upload a light or dark logo"}, func(ctx context.Context, input *logoInput) (*appearanceOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		a, err := uc.Appearance.UploadLogo(ctx, input.Mode, input.Body.MIMEType, input.Body.Data)
		if err != nil {
			return nil, s.mapError("upload-appearance-logo", err, "could not save logo")
		}
		return &appearanceOutput{Body: appearanceFromEntity(a)}, nil
	})

	huma.Register(api, huma.Operation{OperationID: "reset-appearance-logo", Method: http.MethodDelete, Path: "/api/v1/admin/appearance/logo/{mode}", Summary: "Reset a light or dark logo"}, func(ctx context.Context, input *logoDeleteInput) (*appearanceOutput, error) {
		uc := useCases(ctx)
		if _, err := s.requireSession(ctx, input.Session); err != nil {
			return nil, err
		}
		a, err := uc.Appearance.ResetLogo(ctx, input.Mode)
		if err != nil {
			return nil, s.mapError("reset-appearance-logo", err, "could not reset logo")
		}
		return &appearanceOutput{Body: appearanceFromEntity(a)}, nil
	})

	mux.HandleFunc("GET /api/v1/appearance/logo/{mode}", func(w http.ResponseWriter, r *http.Request) {
		uc := useCases(r.Context())
		mode := r.PathValue("mode")
		if !entities.ValidLogoMode(mode) {
			http.NotFound(w, r)
			return
		}
		data, mime, err := uc.Appearance.Logo(r.Context(), mode)
		if err != nil {
			s.logger.Error(logging.CategoryHTTP, "could not load custom logo", slog.String("mode", mode), slog.Any("error", err))
			http.Error(w, "could not load logo", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if len(data) == 0 {
			if s.config.LogoFS == nil {
				http.NotFound(w, r)
				return
			}
			path := "logo.webp"
			if mode == "dark" {
				path = "logo-dark.webp"
			}
			data, err = fs.ReadFile(s.config.LogoFS, path)
			if errors.Is(err, fs.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				s.logger.Error(logging.CategoryHTTP, "could not load default logo", slog.String("mode", mode), slog.Any("error", err))
				http.Error(w, "could not load default logo", http.StatusInternalServerError)
				return
			}
			mime = "image/webp"
		}
		w.Header().Set("Content-Type", mime)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	})
}
