package store

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
)

// Run only in the customer's environment. Use the same secret and namespace
// for the one-time job registration and every observation after that.
func CMDBRegistration(source string, key []byte) (AutomationJobInput, error) {
	if len(key) != 32 || !validAutomationAssetSource(source) {
		return AutomationJobInput{}, ErrInvalid
	}
	return AutomationJobInput{Provider: "cmdb", Source: collector.CatalogAlias(key, "source", "cmdb", source)}, nil
}

func ProjectCMDBDocument(raw []byte, source string, key []byte, scheduled bool, now time.Time) (CMDBImport, time.Time, error) {
	invalid := func() (CMDBImport, time.Time, error) { return CMDBImport{}, time.Time{}, ErrInvalid }
	if len(raw) > 1<<20 || !utf8.Valid(raw) || !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))) {
		return invalid()
	}
	var in struct {
		CMDBImport
		ObservedAt time.Time `json:"observedAt"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF || in.Version != 1 || in.Source != "" && in.Source != source {
		return invalid()
	}
	if scheduled {
		if in.Source == "" || in.ObservedAt.After(now.Add(5*time.Minute)) || !in.ObservedAt.After(now.Add(-24*time.Hour)) {
			return invalid()
		}
		for _, r := range in.Records {
			if r.AssetID != 0 || r.ParentRef == r.SourceRef {
				return invalid()
			}
		}
		// Reordering a response is not a new batch.
		slices.SortFunc(in.Records, func(a, b CMDBRecord) int { return strings.Compare(a.SourceRef, b.SourceRef) })
	}
	in.Source = source
	result, err := ProjectCMDB(in.CMDBImport, key)
	if err != nil || !validCMDBResult(result) {
		return invalid()
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > 512<<10 {
		return invalid()
	}
	return result, in.ObservedAt.UTC(), nil
}
