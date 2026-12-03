package usecases

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image/png"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
	"golang.org/x/image/webp"
)

// AppearanceUseCases manages public brand colors and light/dark logos.
type AppearanceUseCases struct {
	txRunner ports.TransactionRunner
}

func validHexColor(value string) bool {
	if len(value) != 7 || value[0] != '#' {
		return false
	}
	_, err := hex.DecodeString(value[1:])
	return err == nil
}

func validateLogo(mime string, data []byte) error {
	if len(data) == 0 || len(data) > 2*1024*1024 {
		return errors.New("logo must be 1 byte to 2 MiB")
	}
	var width, height int
	switch mime {
	case "image/png":
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return errors.New("invalid PNG")
		}
		width, height = cfg.Width, cfg.Height
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			return errors.New("invalid PNG")
		}
	case "image/webp":
		cfg, err := webp.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return errors.New("invalid WebP")
		}
		width, height = cfg.Width, cfg.Height
		if _, err := webp.Decode(bytes.NewReader(data)); err != nil {
			return errors.New("invalid WebP")
		}
	default:
		return errors.New("logo must be PNG or WebP")
	}
	if width < 1 || height < 1 || width > 2048 || height > 2048 || int64(width)*int64(height) > 2_000_000 {
		return errors.New("logo dimensions exceed 2048 px or 2 million pixels")
	}
	return nil
}

func withReadableContent(a entities.Appearance) entities.Appearance {
	a.LightContent = entities.ReadableContentColor(a.LightPrimary)
	a.DarkContent = entities.ReadableContentColor(a.DarkPrimary)
	return a
}

// Get returns the current public appearance settings.
func (uc *AppearanceUseCases) Get(ctx context.Context) (entities.Appearance, error) {
	var appearance entities.Appearance
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var readErr error
		appearance, readErr = r.Appearance().GetAppearance(ctx)
		return readErr
	})
	if err != nil {
		return entities.Appearance{}, err
	}
	return withReadableContent(appearance), nil
}

// SetColors validates and persists light/dark brand colors.
func (uc *AppearanceUseCases) SetColors(ctx context.Context, light, dark string) (entities.Appearance, error) {
	if !validHexColor(light) || !validHexColor(dark) {
		return entities.Appearance{}, entities.InvalidInput("colors must be six-digit hex values")
	}
	var appearance entities.Appearance
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Appearance().SetColors(ctx, light, dark); err != nil {
			return err
		}
		var readErr error
		appearance, readErr = tx.Appearance().GetAppearance(ctx)
		return readErr
	})
	if err != nil {
		return entities.Appearance{}, err
	}
	return withReadableContent(appearance), nil
}

// UploadLogo validates and stores a custom light or dark logo.
func (uc *AppearanceUseCases) UploadLogo(ctx context.Context, mode, mime, encodedData string) (entities.Appearance, error) {
	if !entities.ValidLogoMode(mode) {
		return entities.Appearance{}, entities.InvalidInput("mode must be light or dark")
	}
	if len(encodedData) > 3*1024*1024 {
		return entities.Appearance{}, entities.InvalidInput("logo is too large")
	}
	data, err := base64.StdEncoding.DecodeString(encodedData)
	if err != nil {
		return entities.Appearance{}, entities.InvalidInput("invalid base64 image")
	}
	if err := validateLogo(mime, data); err != nil {
		return entities.Appearance{}, entities.InvalidInput(err.Error())
	}
	var appearance entities.Appearance
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Appearance().SetLogo(ctx, mode, mime, data); err != nil {
			return err
		}
		var readErr error
		appearance, readErr = tx.Appearance().GetAppearance(ctx)
		return readErr
	})
	if err != nil {
		return entities.Appearance{}, err
	}
	return withReadableContent(appearance), nil
}

// ResetLogo clears a custom logo for light or dark mode.
func (uc *AppearanceUseCases) ResetLogo(ctx context.Context, mode string) (entities.Appearance, error) {
	if !entities.ValidLogoMode(mode) {
		return entities.Appearance{}, entities.InvalidInput("mode must be light or dark")
	}
	var appearance entities.Appearance
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Appearance().ClearLogo(ctx, mode); err != nil {
			return err
		}
		var readErr error
		appearance, readErr = tx.Appearance().GetAppearance(ctx)
		return readErr
	})
	if err != nil {
		return entities.Appearance{}, err
	}
	return withReadableContent(appearance), nil
}

// Logo returns the stored logo bytes and MIME type for light or dark mode.
func (uc *AppearanceUseCases) Logo(ctx context.Context, mode string) ([]byte, string, error) {
	if !entities.ValidLogoMode(mode) {
		return nil, "", entities.InvalidInput("mode must be light or dark")
	}
	var (
		data []byte
		mime string
	)
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var readErr error
		data, mime, readErr = r.Appearance().GetLogo(ctx, mode)
		return readErr
	})
	return data, mime, err
}
