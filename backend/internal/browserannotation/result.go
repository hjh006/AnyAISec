// Package browserannotation defines the private-content-free browser field mapping.
package browserannotation

import "github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"

// PageRef is a random customer-assigned identifier. Page contents and the
// mapping from the identifier to a URL belong exclusively to the customer.
type Input struct {
	AssetID int64   `json:"assetId"`
	PageRef string  `json:"pageRef"`
	ScanID  int64   `json:"scanId,omitempty"`
	Fields  []Field `json:"fields"`
}

type Field struct {
	Slot         int    `json:"slot"`
	ElementKind  string `json:"elementKind"`
	Category     string `json:"category"`
	APIFieldSlot int    `json:"apiFieldSlot,omitempty"`
}

func ValidCategory(category string) bool {
	switch category {
	case "email", "phone", "national_id", "financial_account", "credential", "personal_name", "address", "ip_address", "business", "confidential", "other", "unknown":
		return true
	}
	return false
}

func (input Input) Valid() bool {
	if input.AssetID < 1 || !aisecurity.ValidResultID(input.PageRef) || input.ScanID < 0 || len(input.Fields) < 1 || len(input.Fields) > 100 {
		return false
	}
	seen := make(map[int]bool, len(input.Fields))
	for _, f := range input.Fields {
		if f.Slot < 1 || f.Slot > 65535 || seen[f.Slot] || !ValidCategory(f.Category) || f.APIFieldSlot < 0 || f.APIFieldSlot > 65535 || (f.APIFieldSlot != 0 && input.ScanID == 0) {
			return false
		}
		seen[f.Slot] = true
		switch f.ElementKind {
		case "input", "select", "textarea", "label", "th", "columnheader":
		default:
			return false
		}
	}
	return true
}
