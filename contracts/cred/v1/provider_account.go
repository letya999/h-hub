package v1

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// ProviderAccount derives an internal comparison value from a reviewed provider's identifier.
func ProviderAccount(id string) string {
	if id == "" || len(id) > 512 || strings.TrimSpace(id) != id || strings.ContainsFunc(id, unicode.IsControl) {
		return ""
	}
	value := sha256.Sum256([]byte("hhub/provider-account/v1\x00" + id))
	return hex.EncodeToString(value[:])
}

func ValidProviderLabel(label string) bool {
	return len(label) <= 96 && ProviderAccount(label) != "" && !strings.ContainsFunc(label, func(r rune) bool {
		return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	})
}
