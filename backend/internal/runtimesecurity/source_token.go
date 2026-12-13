package runtimesecurity

import (
	"encoding/base64"
	"strings"
)

const SourceTokenPrefix = "spr_"

func ValidSourceToken(token string) bool {
	value, ok := strings.CutPrefix(token, SourceTokenPrefix)
	if !ok || len(value) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(decoded) == 32
}
