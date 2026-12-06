// Package operationkey implements the versioned, provider-owned identity encoding
// in specs/operation-keys.txt. It performs no network or environment access.
package operationkey

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"
)

const prefix = "pulumi-v1-"

// Create identifies one logical creation across provider restarts. The caller
// must retain namespace in customer configuration and keep it unique per stack.
func Create(namespace, organisation, urn string) (string, error) {
	return derive("abakuc.pulumi.create.v1", namespace, organisation, urn)
}

// Next identifies a successor incarnation. Call only after authorised resolution
// returns a retained tombstone; this function does not validate server authority.
func Next(previousKey, deletedID string) (string, error) {
	if len(previousKey) != len(prefix)+64 || !strings.HasPrefix(previousKey, prefix) {
		return "", errors.New("invalid predecessor operation key")
	}
	for _, c := range previousKey[len(prefix):] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", errors.New("invalid predecessor operation key")
		}
	}
	return derive("abakuc.pulumi.next.v1", previousKey, deletedID)
}

func derive(fields ...string) (string, error) {
	h := sha256.New()
	var size [8]byte
	for _, field := range fields {
		if field == "" || !utf8.ValidString(field) {
			return "", errors.New("operation identity requires nonempty UTF-8 fields")
		}
		binary.BigEndian.PutUint64(size[:], uint64(len(field)))
		_, _ = h.Write(size[:])
		_, _ = h.Write([]byte(field))
	}
	return prefix + hex.EncodeToString(h.Sum(nil)), nil
}
