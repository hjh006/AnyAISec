// Package telemetryref derives customer-local correlation identifiers for
// independent senders that report observations of the same runtime span.
package telemetryref

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

func Alias(key []byte, domain, value string, size int) string {
	if value == "" {
		return ""
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte(domain + "\x00" + value))
	return hex.EncodeToString(h.Sum(nil)[:size])
}
