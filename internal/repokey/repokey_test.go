package repokey_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/valise-dev/valise-cli/internal/repokey"
)

// newKey generates a test signing key. The identities are obviously fake.
func newKey(t *testing.T, name string) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity(name, "test key", name+"@example.invalid",
		&packet.Config{Algorithm: packet.PubKeyAlgoEdDSA})
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return e
}

func fingerprint(e *openpgp.Entity) string {
	return strings.ToUpper(hex.EncodeToString(e.PrimaryKey.Fingerprint))
}

// public returns the public keys of entities, binary.
func public(t *testing.T, entities ...*openpgp.Entity) []byte {
	t.Helper()
	var b bytes.Buffer
	for _, e := range entities {
		if err := e.Serialize(&b); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

// armored returns data in an ASCII-armored block of type blockType.
func armored(t *testing.T, blockType string, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := armor.Encode(&b, blockType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSelect(t *testing.T) {
	t.Parallel()
	vendor, other := newKey(t, "vendor"), newKey(t, "other")
	revoked := newKey(t, "revoked")
	if err := revoked.RevokeKey(packet.KeyRetired, "retired", nil); err != nil {
		t.Fatal(err)
	}
	var private bytes.Buffer
	if err := vendor.SerializePrivate(&private, nil); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name        string
		data        []byte
		fingerprint string
		wantErr     error
	}{
		{name: "binary", data: public(t, vendor), fingerprint: fingerprint(vendor)},
		{name: "armored", data: armored(t, openpgp.PublicKeyType, public(t, vendor)), fingerprint: fingerprint(vendor)},
		{
			name:        "armored after blank lines",
			data:        append([]byte("\n\n"), armored(t, openpgp.PublicKeyType, public(t, vendor))...),
			fingerprint: fingerprint(vendor),
		},
		{name: "two keys keep the matching one", data: public(t, other, vendor), fingerprint: fingerprint(vendor)},
		{
			name:        "two armored keys keep the matching one",
			data:        armored(t, openpgp.PublicKeyType, public(t, vendor, other)),
			fingerprint: fingerprint(vendor),
		},
		{name: "no match", data: public(t, other), fingerprint: fingerprint(vendor), wantErr: repokey.ErrNoMatch},
		{
			name: "pinned key twice", data: public(t, vendor, other, vendor), fingerprint: fingerprint(vendor),
			wantErr: repokey.ErrDuplicate,
		},
		{name: "lowercase fingerprint", data: public(t, vendor), fingerprint: strings.ToLower(fingerprint(vendor)),
			wantErr: repokey.ErrInvalidFingerprint},
		{name: "short fingerprint", data: public(t, vendor), fingerprint: fingerprint(vendor)[:16],
			wantErr: repokey.ErrInvalidFingerprint},
		{name: "revoked", data: public(t, revoked), fingerprint: fingerprint(revoked), wantErr: repokey.ErrRevoked},
		{name: "private key", data: private.Bytes(), fingerprint: fingerprint(vendor), wantErr: repokey.ErrPrivateKey},
		{
			name:        "armored private key",
			data:        armored(t, openpgp.PrivateKeyType, private.Bytes()),
			fingerprint: fingerprint(vendor),
			wantErr:     repokey.ErrPrivateKey,
		},
		{name: "garbage", data: []byte("<html>not found</html>"), fingerprint: fingerprint(vendor), wantErr: repokey.ErrUnreadable},
		{name: "empty", data: nil, fingerprint: fingerprint(vendor), wantErr: repokey.ErrUnreadable},
		{
			name:        "armored garbage",
			data:        []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nnot base64\n-----END PGP PUBLIC KEY BLOCK-----\n"),
			fingerprint: fingerprint(vendor),
			wantErr:     repokey.ErrUnreadable,
		},
		{
			name:        "armored message",
			data:        armored(t, "PGP MESSAGE", []byte("hello")),
			fingerprint: fingerprint(vendor),
			wantErr:     repokey.ErrUnreadable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := repokey.Select(tt.data, tt.fingerprint)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Select() error = %v, want %v", err, tt.wantErr)
				}
				if got != nil {
					t.Errorf("Select() = %d bytes, want none", len(got))
				}
				return
			}
			if err != nil {
				t.Fatalf("Select() error: %v", err)
			}
			keys, err := openpgp.ReadKeyRing(bytes.NewReader(got))
			if err != nil {
				t.Fatalf("read the selected keyring: %v", err)
			}
			if len(keys) != 1 || fingerprint(keys[0]) != tt.fingerprint {
				t.Fatalf("keyring has %d keys, want only %s", len(keys), tt.fingerprint)
			}
			if keys[0].PrivateKey != nil {
				t.Error("keyring holds a private key")
			}
			if !bytes.Equal(got, public(t, vendor)) {
				t.Error("keyring is not the binary public key of the vendor")
			}
		})
	}
}

func TestSelectAtExpiry(t *testing.T) {
	t.Parallel()
	created := time.Date(2026, time.January, 10, 12, 0, 0, 0, time.UTC)
	const lifetime = 30 * 24 * time.Hour
	expiring, err := openpgp.NewEntity("expiring", "test key", "expiring@example.invalid", &packet.Config{
		Algorithm:       packet.PubKeyAlgoEdDSA,
		KeyLifetimeSecs: uint32(lifetime / time.Second),
		Time:            func() time.Time { return created },
	})
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	data, fp := public(t, expiring), fingerprint(expiring)

	if _, err := repokey.SelectAt(data, fp, created.Add(lifetime-time.Hour)); err != nil {
		t.Errorf("SelectAt() before the expiry error: %v", err)
	}
	got, err := repokey.SelectAt(data, fp, created.Add(lifetime+time.Hour))
	if !errors.Is(err, repokey.ErrExpired) {
		t.Fatalf("SelectAt() after the expiry error = %v, want %v", err, repokey.ErrExpired)
	}
	if got != nil {
		t.Errorf("SelectAt() = %d bytes, want none", len(got))
	}
	if want := "key " + fp + " expired on 2026-02-09"; !strings.Contains(err.Error(), want) {
		t.Errorf("SelectAt() error = %q, want it to contain %q", err, want)
	}
}

func TestSelectDuplicateMessage(t *testing.T) {
	t.Parallel()
	vendor := newKey(t, "vendor")
	_, err := repokey.Select(public(t, vendor, vendor), fingerprint(vendor))
	if want := "key " + fingerprint(vendor) + " appears more than once"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Select() error = %v, want it to contain %q", err, want)
	}
}
