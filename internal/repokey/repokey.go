// Package repokey selects the signing key of a third-party apt repository
// from the file its vendor publishes, by its pinned fingerprint.
//
// It implements the contract of catalog.RepoKey: the downloaded file is
// trusted only through the key whose primary fingerprint equals the pinned
// one exactly; any other key in the file is discarded. It parses OpenPGP
// data and does no I/O.
package repokey

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
)

// Errors of Select. Every error Select returns wraps one of them.
var (
	// ErrInvalidFingerprint means the pinned fingerprint is not 40
	// uppercase hexadecimal digits.
	ErrInvalidFingerprint = errors.New("invalid fingerprint")
	// ErrUnreadable means the data is not an OpenPGP key, armored or
	// binary.
	ErrUnreadable = errors.New("not an OpenPGP public key")
	// ErrNoMatch means no key in the data has the pinned fingerprint.
	ErrNoMatch = errors.New("no key with the pinned fingerprint")
	// ErrRevoked means the key with the pinned fingerprint is revoked.
	ErrRevoked = errors.New("key revoked")
	// ErrExpired means the primary key with the pinned fingerprint has
	// expired: apt would refuse the signatures it makes.
	ErrExpired = errors.New("expired")
	// ErrDuplicate means more than one key of the data has the pinned
	// fingerprint, so which one apt would trust is ambiguous.
	ErrDuplicate = errors.New("appears more than once")
	// ErrPrivateKey means the data holds a private key, which a vendor
	// never publishes.
	ErrPrivateKey = errors.New("private key")
)

// fingerprintPattern is a version 4 OpenPGP fingerprint as the catalog
// pins it.
var fingerprintPattern = regexp.MustCompile(`^[0-9A-F]{40}$`)

// armorHeader starts an ASCII-armored OpenPGP block.
const armorHeader = "-----BEGIN PGP "

// Select returns the key of data whose primary key fingerprint is
// fingerprint, alone, as a binary OpenPGP public keyring that apt reads
// with Signed-By. data may be armored or binary and may hold several keys;
// the others are discarded. Select fails when the data cannot be read,
// when no key matches, when more than one key matches, when the matching
// key is revoked or expired now and when the data holds a private key.
func Select(data []byte, fingerprint string) ([]byte, error) {
	return SelectAt(data, fingerprint, time.Now())
}

// SelectAt is Select with revocation and expiry checked at the time now.
func SelectAt(data []byte, fingerprint string, now time.Time) ([]byte, error) {
	if !fingerprintPattern.MatchString(fingerprint) {
		return nil, fmt.Errorf("%w %q: want 40 uppercase hexadecimal digits", ErrInvalidFingerprint, fingerprint)
	}
	keys, err := readKeys(data)
	if err != nil {
		return nil, err
	}
	var found *openpgp.Entity
	for _, e := range keys {
		if e.PrivateKey != nil {
			return nil, fmt.Errorf("the key file holds a %w; refusing it", ErrPrivateKey)
		}
		if primaryFingerprint(e) != fingerprint {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("key %s %w in the key file; refusing it", fingerprint, ErrDuplicate)
		}
		found = e
	}
	if found == nil {
		return nil, fmt.Errorf("%w %s: the key file has %s", ErrNoMatch, fingerprint, describe(keys))
	}
	if found.Revoked(now) {
		return nil, fmt.Errorf("%w: %s", ErrRevoked, fingerprint)
	}
	if expiry, ok := expiration(found); ok && now.After(expiry) {
		return nil, fmt.Errorf("key %s %w on %s", fingerprint, ErrExpired, expiry.UTC().Format(time.DateOnly))
	}
	var out bytes.Buffer
	if err := found.Serialize(&out); err != nil {
		return nil, fmt.Errorf("export key %s: %w", fingerprint, err)
	}
	return out.Bytes(), nil
}

// readKeys reads the keys of data, armored or binary.
func readKeys(data []byte) (openpgp.EntityList, error) {
	read := openpgp.ReadKeyRing
	if strings.HasPrefix(string(bytes.TrimLeft(data, " \t\r\n")), armorHeader) {
		read = openpgp.ReadArmoredKeyRing
	}
	keys, err := read(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: no key found", ErrUnreadable)
	}
	return keys, nil
}

// expiration returns when the primary key of e expires, from the key
// lifetime of its primary self-signature; ok is false when it never
// expires.
func expiration(e *openpgp.Entity) (expiry time.Time, ok bool) {
	if e.PrimaryKey == nil {
		return time.Time{}, false
	}
	sig, _ := e.PrimarySelfSignature()
	if sig == nil || sig.KeyLifetimeSecs == nil || *sig.KeyLifetimeSecs == 0 {
		return time.Time{}, false
	}
	return e.PrimaryKey.CreationTime.Add(time.Duration(*sig.KeyLifetimeSecs) * time.Second), true
}

// primaryFingerprint is the fingerprint of the primary key of e in
// uppercase hexadecimal.
func primaryFingerprint(e *openpgp.Entity) string {
	if e.PrimaryKey == nil {
		return ""
	}
	return strings.ToUpper(hex.EncodeToString(e.PrimaryKey.Fingerprint))
}

// describe lists the fingerprints of keys for an error message.
func describe(keys openpgp.EntityList) string {
	fps := make([]string, 0, len(keys))
	for _, e := range keys {
		fps = append(fps, primaryFingerprint(e))
	}
	return strings.Join(fps, ", ")
}
