package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func projectRegressionPack(input io.Reader, encodedKey string) (store.AISecurityRegressionPack, error) {
	var empty store.AISecurityRegressionPack
	key, err := hex.DecodeString(encodedKey)
	if err != nil || len(key) != 32 {
		return empty, errors.New("SCARLET_AI_PACK_PRIVACY_KEY must contain a customer-held 32-byte key encoded as hex")
	}
	const limit = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(input, limit+1))
	var pack store.AISecurityRegressionPack
	if err != nil || len(raw) > limit || !utf8.Valid(raw) || !uniqueContractJSON(json.NewDecoder(bytes.NewReader(raw)), 0) || decodeInput(raw, &pack) != nil {
		return empty, errors.New("invalid local regression recipe")
	}
	out, err := store.PrepareCustomerRegressionPack(key, pack)
	if err != nil {
		return empty, errors.New("invalid local regression recipe")
	}
	return out, nil
}
