package main

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

var errModelSync = errors.New("local classification model not confirmed")

func syncModel(ctx context.Context, cfg configuration, client *http.Client, dir, node string, key []byte) (bool, error) {
	if len(key) != 32 || !classificationml.IsRef(node) || dir == "" {
		return false, errModelSync
	}
	lock, err := classificationml.LockDirectory(dir)
	if err != nil {
		return false, errModelSync
	}
	defer lock.Close()
	remove := func() error { return classificationml.Withdraw(dir) }
	started := time.Now()
	input, _ := json.Marshal(map[string]string{"nodeRef": node})
	code, body, e := postPlatform(ctx, client, cfg, "models/desired", input)
	if e != nil {
		return false, errModelSync
	}
	if code == 204 {
		return false, remove()
	}
	if code == 401 || code == 403 || code == 409 || code == 422 {
		_ = remove()
		return false, errModelSync
	}
	var a store.ModelAdoption
	if code != 200 || jsonv2.Unmarshal(body, &a, jsonv2.RejectUnknownMembers(true)) != nil || a.NodeRef != node || a.Status != "requested" && a.Status != "adopted" ||
		a.IssuedAt < 1 || a.Challenge == "" || a.Generation < 1 || a.AssignmentID < 1 || !classificationml.IsRef(a.ModelDigest) {
		return false, errModelSync
	}
	// The platform authorizes staging separately from the final local receipt.
	// A crash on either side of the permit must not record a model as adopted.
	report := func(input store.ModelAdoption, status string) (int, []byte, error) {
		input.Status = status
		raw, _ := json.Marshal(input)
		return postPlatform(ctx, client, cfg, "models/receipts", raw)
	}
	failed := func(input store.ModelAdoption) (bool, error) {
		outcome := "failed"
		if remove() != nil {
			outcome = "unknown"
		}
		_, _, _ = report(input, outcome)
		return false, errModelSync
	}
	staged := classificationml.ActiveModel{NodeRef: node, Digest: a.ModelDigest, Generation: a.Generation, Assignment: a.AssignmentID, CheckedAt: started.UTC()}
	if e := classificationml.StageActive(dir, key, staged); e != nil {
		return failed(a)
	}
	code, body, e = report(a, "prepared")
	var permit store.ModelAdoption
	if e != nil || code != http.StatusOK || jsonv2.Unmarshal(body, &permit, jsonv2.RejectUnknownMembers(true)) != nil ||
		permit.Status != "authorized" || permit.Challenge == "" || permit.Challenge == a.Challenge ||
		permit.Generation != a.Generation || permit.AssignmentID != a.AssignmentID || permit.ModelDigest != a.ModelDigest ||
		permit.NodeRef != node || permit.IssuedAt != a.IssuedAt || time.Since(started) >= time.Minute {
		_ = remove()
		return false, errModelSync
	}
	if classificationml.ConfirmActive(dir, key, staged) != nil {
		return failed(permit)
	}
	_, current, readErr := classificationml.LoadActive(dir, key, node, time.Now())
	if readErr != nil || current.Assignment != a.AssignmentID || current.Generation != a.Generation ||
		current.Digest != a.ModelDigest || !current.CheckedAt.Equal(staged.CheckedAt) {
		return failed(permit)
	}
	code, _, e = report(permit, "adopted")
	if e != nil || code != http.StatusNoContent {
		_ = remove()
		return false, errModelSync
	}
	return true, nil
}
