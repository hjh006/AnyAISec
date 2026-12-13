package store

import (
	"bytes"
	"encoding/json"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
)

const deliveryResultVersion = "scarlet-evidence-delivery-v2"

type deliveryEnvelope struct {
	SchemaVersion  string          `json:"schemaVersion"`
	DeliveryID     int64           `json:"deliveryId"`
	ResourceKind   string          `json:"resourceKind"`
	ResourceID     int64           `json:"resourceId"`
	SnapshotDigest string          `json:"snapshotDigest"`
	Snapshot       json.RawMessage `json:"snapshot"`
}

type deliveryPublicationItem struct {
	Asset    deliveryAssetResult     `json:"asset"`
	Revision int64                   `json:"revision"`
	Origin   string                  `json:"origin,omitempty"`
	Taxonomy *deliveryTaxonomyResult `json:"taxonomy,omitempty"`
	Standard *deliveryStandardResult `json:"standard,omitempty"`
}
type deliveryAssetResult struct {
	ID                int64  `json:"id"`
	Category          string `json:"category"`
	BusinessLevel     string `json:"businessLevel"`
	StatutoryCategory string `json:"statutoryCategory"`
}
type deliveryTaxonomyResult struct {
	ID       int64 `json:"id"`
	Revision int64 `json:"revision"`
}
type deliveryStandardResult struct {
	ID        string `json:"id"`
	LevelCode string `json:"levelCode,omitempty"`
	RuleID    string `json:"ruleId,omitempty"`
}

func deliveryResultSnapshot(kind string, resource int64, snapshot json.RawMessage) (any, error) {
	switch kind {
	case "security_event":
		var event SecurityEventInput
		if json.Unmarshal(snapshot, &event) != nil || event.ObservedAt.IsZero() {
			return nil, ErrConflict
		}
		return operationsEventView(OperationsSecurityEvent{ID: resource, SecurityEventInput: event}).SecurityEventInput, nil
	case "classification_publication":
		var p ClassificationPublication
		if json.Unmarshal(snapshot, &p) != nil || p.ID != resource || p.Status != "published" || len(p.Items) == 0 {
			return nil, ErrConflict
		}
		items := make([]deliveryPublicationItem, 0, len(p.Items))
		for _, item := range p.Items {
			a := item.Asset
			if a.ID <= 0 || item.Revision < 0 {
				return nil, ErrConflict
			}
			projected := deliveryPublicationItem{
				Revision: item.Revision, Origin: resultEnum(item.Origin, "manual", "automatic"),
				Asset: deliveryAssetResult{ID: a.ID,
					Category:          resultEnum(a.Category, "unknown", "business", "personal", "sensitive_personal"),
					BusinessLevel:     resultEnum(a.BusinessLevel, "unknown", "internal", "confidential"),
					StatutoryCategory: resultEnum(a.StatutoryCategory, "unknown", "general", "important", "core")},
			}
			if t := item.Taxonomy; t != nil {
				projected.Taxonomy = &deliveryTaxonomyResult{t.ID, t.Revision}
			}
			if s := item.Standard; s != nil {
				if ref, err := classificationstandards.Select(s.ID, s.LevelCode, s.RuleID, projected.Asset.StatutoryCategory); err == nil && ref != nil {
					projected.Standard = &deliveryStandardResult{ref.ID, ref.LevelCode, ref.RuleID}
				}
			}
			items = append(items, projected)
		}
		return struct {
			ID     int64                     `json:"id"`
			Status string                    `json:"status"`
			Items  []deliveryPublicationItem `json:"items"`
		}{p.ID, "published", items}, nil
	default:
		return nil, ErrInvalid
	}
}

// MatchesClassificationDeliveryResult rebuilds the allowlisted result before a
// customer-side agent sends any bytes to the configured receiver.
func MatchesClassificationDeliveryResult(canonical []byte, delivery ClassificationDelivery) bool {
	var envelope deliveryEnvelope
	if json.Unmarshal(canonical, &envelope) != nil || envelope.SchemaVersion != deliveryResultVersion {
		return false
	}
	expected, _, err := encodeDeliveryResult(delivery.ID, delivery.ResourceKind, delivery.ResourceID, envelope.Snapshot)
	return err == nil && bytes.Equal(canonical, expected)
}

func encodeDeliveryResult(id int64, kind string, resource int64, snapshot json.RawMessage) ([]byte, string, error) {
	result, err := deliveryResultSnapshot(kind, resource, snapshot)
	if err != nil {
		return nil, "", err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, "", err
	}
	projected, digest, err := CanonicalClassificationDelivery(raw)
	if err != nil {
		return nil, "", err
	}
	raw, err = json.Marshal(deliveryEnvelope{deliveryResultVersion, id, kind, resource, digest, projected})
	if err != nil {
		return nil, "", err
	}
	return CanonicalClassificationDelivery(raw)
}
