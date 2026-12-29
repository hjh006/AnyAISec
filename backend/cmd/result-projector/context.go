package main

import (
	"encoding/hex"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"

	"github.com/hjh006/scarlet-plume/backend/internal/evaluation"
)

func projectContext(reader io.Reader, secret string) (any, error) {
	const limit = 1 << 20
	rejected := errors.New("invalid local context sample set or assessment key")
	key, e := hex.DecodeString(secret)
	if e != nil || len(key) != 32 {
		return nil, rejected
	}
	raw, e := io.ReadAll(io.LimitReader(reader, limit+1))
	var input struct {
		Samples []evaluation.ContextSample `json:"samples"`
	}
	if e != nil || len(raw) > limit || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, rejected
	}
	out, e := evaluation.CompareContext(key, input.Samples)
	if e != nil {
		return nil, rejected
	}
	return out, nil
}
