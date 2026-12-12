package usecases

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

// sealed-v1 envelope (docs/API.md, "Push relay"):
//
//	0x01 || eph_pk(32) || nonce(12) || ChaCha20-Poly1305(ct||tag) || Ed25519 sig(64)
//
// key  = HKDF-SHA256(X25519(eph_sk, dev_pk), salt = eph_pk||dev_pk, info = "tickify-sealed-v1")
// aad  = "tickify-sealed-v1:" || device_id
// sig  = Ed25519(server_sign_sk, header || ct || aad)
const (
	sealedVersion     = 0x01
	sealedInfo        = "tickify-sealed-v1"
	sealedHeaderLen   = 1 + 32 + chacha20poly1305.NonceSize
	maxSealedPlainLen = 2048
)

var errSealedPlaintextTooLarge = errors.New("sealed plaintext exceeds 2048 bytes")

func sealedAAD(deviceID string) []byte {
	return []byte(sealedInfo + ":" + deviceID)
}

func sealedKey(shared, ephPub, devPub []byte) ([]byte, error) {
	salt := make([]byte, 0, 64)
	salt = append(salt, ephPub...)
	salt = append(salt, devPub...)
	return hkdf.Key(sha256.New, shared, salt, sealedInfo, chacha20poly1305.KeySize)
}

// sealForDevice encrypts plaintext for one device and signs the envelope with the server key.
// ephSeed and nonce may be nil (random); tests pass fixed values to reproduce the spec vectors.
func sealForDevice(devPub []byte, deviceID string, plaintext []byte, signKey ed25519.PrivateKey, ephSeed, nonce []byte, rng io.Reader) (string, error) {
	if len(plaintext) > maxSealedPlainLen {
		return "", errSealedPlaintextTooLarge
	}
	if rng == nil {
		rng = rand.Reader
	}
	curve := ecdh.X25519()
	peer, err := curve.NewPublicKey(devPub)
	if err != nil {
		return "", err
	}
	var eph *ecdh.PrivateKey
	if ephSeed != nil {
		eph, err = curve.NewPrivateKey(ephSeed)
	} else {
		eph, err = curve.GenerateKey(rng)
	}
	if err != nil {
		return "", err
	}
	shared, err := eph.ECDH(peer)
	if err != nil {
		return "", err
	}
	ephPub := eph.PublicKey().Bytes()
	key, err := sealedKey(shared, ephPub, devPub)
	if err != nil {
		return "", err
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return "", err
	}
	if nonce == nil {
		nonce = make([]byte, chacha20poly1305.NonceSize)
		if _, err := io.ReadFull(rng, nonce); err != nil {
			return "", err
		}
	}
	aad := sealedAAD(deviceID)
	out := make([]byte, 0, sealedHeaderLen+len(plaintext)+aead.Overhead()+ed25519.SignatureSize)
	out = append(out, sealedVersion)
	out = append(out, ephPub...)
	out = append(out, nonce...)
	out = aead.Seal(out, nonce, plaintext, aad)
	signed := make([]byte, 0, len(out)+len(aad))
	signed = append(signed, out...)
	signed = append(signed, aad...)
	out = append(out, ed25519.Sign(signKey, signed)...)
	return base64.RawURLEncoding.EncodeToString(out), nil
}

// openSealed is the device-side inverse, used by tests to check the envelope end to end.
func openSealed(sealed string, devPriv *ecdh.PrivateKey, deviceID string, signPub ed25519.PublicKey) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	if len(raw) < sealedHeaderLen+chacha20poly1305.Overhead+ed25519.SignatureSize || raw[0] != sealedVersion {
		return nil, errors.New("invalid sealed envelope")
	}
	body := raw[:len(raw)-ed25519.SignatureSize]
	sig := raw[len(raw)-ed25519.SignatureSize:]
	aad := sealedAAD(deviceID)
	signed := append(append([]byte{}, body...), aad...)
	if !ed25519.Verify(signPub, signed, sig) {
		return nil, errors.New("invalid sealed signature")
	}
	ephPub := body[1:33]
	nonce := body[33:sealedHeaderLen]
	peer, err := ecdh.X25519().NewPublicKey(ephPub)
	if err != nil {
		return nil, err
	}
	shared, err := devPriv.ECDH(peer)
	if err != nil {
		return nil, err
	}
	key, err := sealedKey(shared, ephPub, devPriv.PublicKey().Bytes())
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, nonce, body[sealedHeaderLen:], aad)
}
