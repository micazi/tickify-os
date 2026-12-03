package usecases

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

func (uc *AdminUseCases) totpAEAD() (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, []byte(uc.secretKey))
	_, _ = mac.Write([]byte("tickify/totp/encryption/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (uc *AdminUseCases) encryptTOTP(secret string) (string, error) {
	aead, err := uc.totpAEAD()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	encrypted := aead.Seal(nonce, nonce, []byte(secret), nil)
	return base64.RawStdEncoding.EncodeToString(encrypted), nil
}

func (uc *AdminUseCases) decryptTOTP(encoded string) (string, error) {
	aead, err := uc.totpAEAD()
	if err != nil {
		return "", err
	}
	data, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(data) < aead.NonceSize() {
		return "", errors.New("invalid encrypted TOTP secret")
	}
	plain, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func newTOTPSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), nil
}

func otpAt(secret string, step int64) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		return "", err
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	number := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", number%1000000), nil
}

func matchingOTPStep(secret, code string, now time.Time, last int64) (int64, bool) {
	if len(code) != 6 {
		return 0, false
	}
	for _, char := range code {
		if char < '0' || char > '9' {
			return 0, false
		}
	}
	current := now.Unix() / 30
	for _, step := range []int64{current, current - 1, current + 1} {
		if step <= last {
			continue
		}
		expected, err := otpAt(secret, step)
		if err == nil && subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func (uc *AdminUseCases) consumeSecondFactorTx(ctx context.Context, tx ports.WriteTx, account entities.AdminAccount, code string, now time.Time) (bool, error) {
	if account.TOTPSecret == "" {
		return false, nil
	}
	secret, err := uc.decryptTOTP(account.TOTPSecret)
	if err != nil {
		return false, err
	}
	if step, ok := matchingOTPStep(secret, code, now, account.TOTPLastStep); ok {
		return tx.Admin().UpdateTOTPLastStep(ctx, step)
	}
	return tx.Admin().ConsumeRecoveryCode(ctx, hashRecoveryCode(code))
}

func totpURI(username, secret string) string {
	u := url.URL{Scheme: "otpauth", Host: "totp", Path: "/Tickify:" + username}
	query := url.Values{}
	query.Set("secret", secret)
	query.Set("issuer", "Tickify")
	query.Set("algorithm", "SHA1")
	query.Set("digits", "6")
	query.Set("period", strconv.Itoa(30))
	u.RawQuery = query.Encode()
	return u.String()
}
