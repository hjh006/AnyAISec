package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/browserannotation"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

// Only the customer process sees extension metadata. DOM names and labels
// serve as local classification hints; no URL, free text or digest is emitted.
func projectBrowserAnnotation(r io.Reader, assetID, scanID int64, pageRef string) (browserannotation.Input, error) {
	var invalid = errors.New("invalid local browser annotation")
	var empty browserannotation.Input
	const limit = 96 << 10
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(data) > limit {
		return empty, invalid
	}
	var source struct {
		Version int `json:"version"`
		Fields  []struct {
			Name, Label, Category, ElementKind, Locator string
		} `json:"fields"`
	}
	if json.Unmarshal(data, &source) != nil || source.Version != 1 || len(source.Fields) < 1 || len(source.Fields) > 100 {
		return empty, invalid
	}
	if pageRef == "" {
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return empty, errors.New("could not allocate page reference")
		}
		pageRef = hex.EncodeToString(id[:])
	}
	out := browserannotation.Input{AssetID: assetID, ScanID: scanID, PageRef: pageRef}
	for i, field := range source.Fields {
		category := field.Category
		if !browserannotation.ValidCategory(category) {
			category = collector.MetadataSensitivity(field.Name, "")
			if category == "" {
				category = collector.MetadataSensitivity(field.Label, "")
			}
			if category == "" {
				category = "unknown"
			}
		}
		// Extension selection can skip fields. Preserve the original DOM slot.
		slot := i + 1
		if field.Locator != "" {
			number, ok := strings.CutPrefix(field.Locator, field.ElementKind+":visible-field(")
			number, closed := strings.CutSuffix(number, ")")
			if !ok || !closed {
				return empty, invalid
			}
			slot, err = strconv.Atoi(number)
			if err != nil {
				return empty, invalid
			}
		}
		out.Fields = append(out.Fields, browserannotation.Field{Slot: slot, Category: category, ElementKind: field.ElementKind})
	}
	if !out.Valid() {
		return empty, invalid
	}
	return out, nil
}
