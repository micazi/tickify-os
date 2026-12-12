package usecases

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
)

type sealedVectors struct {
	DevicePrivateKey string `json:"device_private_key"`
	DevicePublicKey  string `json:"device_public_key"`
	ServerSignSeed   string `json:"server_sign_private_key_seed"`
	ServerSignPublic string `json:"server_sign_public_key"`
	Cases            []struct {
		Name      string `json:"name"`
		DeviceID  string `json:"device_id"`
		EphSeed   string `json:"ephemeral_private_key"`
		Nonce     string `json:"nonce"`
		Plaintext string `json:"plaintext_utf8"`
		Sealed    string `json:"sealed"`
		Expect    string `json:"expect"`
	} `json:"cases"`
}

func b64u(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return b
}

// TestSealedV1Vectors checks the Go implementation against the shared sealed-v1 test vectors
// (testdata/sealed-v1-vectors.json; the mobile app tests the same file).
func TestSealedV1Vectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/sealed-v1-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v sealedVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	devPriv, err := ecdh.X25519().NewPrivateKey(b64u(t, v.DevicePrivateKey))
	if err != nil {
		t.Fatal(err)
	}
	if got := base64.RawURLEncoding.EncodeToString(devPriv.PublicKey().Bytes()); got != v.DevicePublicKey {
		t.Fatalf("device public key = %s, want %s", got, v.DevicePublicKey)
	}
	signKey := ed25519.NewKeyFromSeed(b64u(t, v.ServerSignSeed))
	signPub := signKey.Public().(ed25519.PublicKey)
	if got := base64.RawURLEncoding.EncodeToString(signPub); got != v.ServerSignPublic {
		t.Fatalf("server sign public key = %s, want %s", got, v.ServerSignPublic)
	}
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.Expect == "reject" {
				if _, err := openSealed(c.Sealed, devPriv, c.DeviceID, signPub); err == nil {
					t.Fatal("expected the envelope to be rejected")
				}
				return
			}
			got, err := sealForDevice(devPriv.PublicKey().Bytes(), c.DeviceID, []byte(c.Plaintext), signKey, b64u(t, c.EphSeed), b64u(t, c.Nonce), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.Sealed {
				t.Fatalf("sealed mismatch\n got %s\nwant %s", got, c.Sealed)
			}
			plain, err := openSealed(got, devPriv, c.DeviceID, signPub)
			if err != nil || string(plain) != c.Plaintext {
				t.Fatalf("open = %q, %v", plain, err)
			}
		})
	}
}

func TestSealRandomRoundTripAndLimit(t *testing.T) {
	devPriv, _ := ecdh.X25519().GenerateKey(nil)
	_, signKey, _ := ed25519.GenerateKey(nil)
	sealed, err := sealForDevice(devPriv.PublicKey().Bytes(), "dev1", []byte(`{"v":1}`), signKey, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openSealed(sealed, devPriv, "dev1", signKey.Public().(ed25519.PublicKey)); err != nil {
		t.Fatal(err)
	}
	if _, err := sealForDevice(devPriv.PublicKey().Bytes(), "dev1", make([]byte, 2049), signKey, nil, nil, nil); err == nil {
		t.Fatal("expected size error")
	}
}
