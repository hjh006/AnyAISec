package main

import (
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
)

// Model files are local to the customer. Publish an immutable, 0600 file by
// linking a complete temporary file. Never overwrite an existing artifact.
func projectClassificationModel(reader io.Reader, folder, secret string) (any, error) {
	rejected := errors.New("invalid private model, local directory or classification release input")
	key, e := hex.DecodeString(secret)
	if e != nil || len(key) != 32 || !classificationml.PrivateDirectory(folder) {
		return nil, rejected
	}
	const limit = 1 << 20
	raw, e := io.ReadAll(io.LimitReader(reader, limit+1))
	if e != nil || len(raw) > limit {
		return nil, rejected
	}
	var in struct {
		Family   string                     `json:"family"`
		Version  string                     `json:"version"`
		MinScore float64                    `json:"minScore"`
		Examples []classificationml.Example `json:"examples"`
	}
	if jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, rejected
	}
	if in.MinScore == 0 {
		in.MinScore = .65
	}
	p, m, e := classificationml.ProjectRelease(key, in.Family, in.Version, in.Examples, in.MinScore)
	if e != nil {
		return nil, rejected
	}
	body, e := json.Marshal(m)
	if e != nil {
		return nil, rejected
	}
	filename := filepath.Join(folder, p.ModelDigest+".json")
	file, e := os.CreateTemp(folder, ".model-*")
	if e != nil {
		return nil, rejected
	}
	defer os.Remove(file.Name())
	_, e = file.Write(body)
	if e == nil {
		e = file.Sync()
	}
	if closeErr := file.Close(); closeErr != nil || e != nil {
		return nil, rejected
	}
	if e = os.Link(file.Name(), filename); e != nil {
		if !classificationml.HasArtifact(folder, key, p.ModelDigest) {
			return nil, rejected
		}
	}
	return p, nil
}

func projectClassificationPrediction(reader io.Reader, folder, secret, node string) (any, error) {
	rejected := errors.New("classification input rejected or no authorized local model")
	key, e := hex.DecodeString(secret)
	if e != nil || len(key) != 32 || strings.EqualFold(secret, node) {
		return nil, rejected
	}
	const limit = 512 << 10
	raw, e := io.ReadAll(io.LimitReader(reader, limit+1))
	var in struct {
		Texts []string `json:"texts"`
	}
	if e != nil || len(raw) > limit || jsonv2.Unmarshal(raw, &in, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, rejected
	}
	out, e := classificationml.PredictActive(folder, key, node, in.Texts)
	if e != nil {
		return nil, rejected
	}
	return out, nil
}
