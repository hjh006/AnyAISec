package datasafety

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// TransferReference is a customer source assertion. It is neither an identity
// token nor proof that a receiver accepted any bytes.
type TransferReference struct {
	KeyRef     string `json:"keyRef"`
	TraceRef   string `json:"traceRef"`
	ContentRef string `json:"contentRef"`
}

func (r TransferReference) Valid() bool {
	key, ok := strings.CutPrefix(r.KeyRef, "td1_")
	return ok && digestPattern.MatchString(key) && digestPattern.MatchString(r.TraceRef) && digestPattern.MatchString(r.ContentRef) && key != r.TraceRef && key != r.ContentRef && r.TraceRef != r.ContentRef
}
func transferMAC(key []byte, purpose, value string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("scarlet/transfer/v1\x00" + purpose + "\x00" + value))
	return hex.EncodeToString(m.Sum(nil))
}
func TransferKeyRef(key []byte) (string, error) {
	if len(key) != 32 {
		return "", ErrContext
	}
	return "td1_" + transferMAC(key, "registration", ""), nil
}

// NewTransferReference derives a content tag scoped to one random 16-byte
// operation token shared across authorized transfer stages.
func NewTransferReference(key []byte, token, contentSHA256 string) (TransferReference, error) {
	v, e := hex.DecodeString(token)
	if e != nil || len(v) != 16 || hex.EncodeToString(v) != token || !digestPattern.MatchString(contentSHA256) {
		return TransferReference{}, ErrContext
	}
	k, e := TransferKeyRef(key)
	if e != nil {
		return TransferReference{}, e
	}
	return TransferReference{KeyRef: k, TraceRef: transferMAC(key, "trace", token), ContentRef: transferMAC(key, "content", token+"\x00"+contentSHA256)}, nil
}
