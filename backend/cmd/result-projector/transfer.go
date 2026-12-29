package main

import (
	"encoding/hex"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
)

func projectTransfer(kind string, input io.Reader, encoded string) (any, error) {
	bad := errors.New("invalid local transfer evidence or privacy key")
	key, e := hex.DecodeString(encoded)
	if e != nil || len(key) != 32 {
		return nil, bad
	}
	defer clear(key)
	if kind == "transfer_domain" {
		id, e := datasafety.TransferKeyRef(key)
		if e != nil {
			return nil, bad
		}
		return map[string]string{"keyRef": id}, nil
	}
	var local struct {
		Attempt string                   `json:"attempt"`
		SHA256  string                   `json:"sha256"`
		Event   store.SecurityEventInput `json:"event"`
	}
	raw, e := io.ReadAll(io.LimitReader(input, 65537))
	if e != nil || len(raw) > 65536 || jsonv2.Unmarshal(raw, &local, jsonv2.RejectUnknownMembers(true)) != nil ||
		local.Event.Transfer != nil || local.Event.DataContext == nil || local.Event.DataContext.FileDigest != "" && local.Event.DataContext.FileDigest != local.SHA256 {
		return nil, bad
	}
	ref, e := datasafety.NewTransferReference(key, local.Attempt, local.SHA256)
	if e != nil {
		return nil, bad
	}
	local.Event.Transfer = &ref
	// Only the keyed, operation-scoped tag leaves this projection.
	local.Event.DataContext.FileDigest = ""
	event, e := store.ProjectExternalEvent(local.Event, key, "transfer-v1", time.Now().UTC())
	if e != nil {
		return nil, bad
	}
	return event, nil
}
