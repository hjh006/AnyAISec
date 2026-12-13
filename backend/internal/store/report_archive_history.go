package store

import (
	"encoding/json"
	"time"
)

// Decode historical snapshots by type before returning fields. Arbitrary
// properties in old evidence and notes must not become current API results.
func archiveHistoryResult(action string, raw []byte) (map[string]any, string) {
	out := map[string]any{}
	var s struct {
		Retention         *ReportArchiveRetention   `json:"retention"`
		Evidence          *archiveRetentionEvidence `json:"evidence"`
		ContentDigest     string                    `json:"contentDigest"`
		SummaryDigest     string                    `json:"summaryDigest"`
		ArchiveDigest     string                    `json:"archiveDigest"`
		ExportDigest      string                    `json:"exportDigest"`
		Format            string                    `json:"format"`
		Bytes             int64                     `json:"bytes"`
		GeneratedAt       *time.Time                `json:"generatedAt"`
		RetainUntil       *time.Time                `json:"retainUntil"`
		RetentionRevision int64                     `json:"retentionRevision"`
		DecisionActor     *int64                    `json:"decisionActor"`
		LegalHold         bool                      `json:"legalHold"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return out, ""
	}
	for key, digest := range map[string]string{"archiveDigest": s.ArchiveDigest, "exportDigest": s.ExportDigest, "contentDigest": s.ContentDigest, "summaryDigest": s.SummaryDigest} {
		if digestPattern.MatchString(digest) {
			out[key] = digest
		}
	}
	switch action {
	case "export_prepared":
		out["format"] = resultEnum(s.Format, "json", "html")
		out["bytes"] = s.Bytes
		out["deliveryStatus"] = "prepared"
		out["externalStorageStatus"] = "unverified"
		return out, "服务器已准备导出字节；未确认浏览器保存或外部存储。"
	case "rotation_purged":
		out["generatedAt"] = s.GeneratedAt
		out["retentionRevision"] = s.RetentionRevision
		out["retainUntil"] = s.RetainUntil
		out["legalHold"] = s.LegalHold
		out["decisionActor"] = s.DecisionActor
		return out, "归档已轮换"
	case "hold", "extend", "release_hold", "allow_rotation":
		out["evidenceBoundary"] = archiveEvidenceBoundary
		if s.Evidence != nil {
			if !resultEvidenceKind(s.Evidence.Kind) {
				s.Evidence.Kind = "other"
			}
			out["evidence"] = s.Evidence
		}
		if s.Retention != nil {
			ret := resultArchiveRetention(*s.Retention)
			out["retention"] = ret
			return out, ret.Basis
		}
	}
	return out, ""
}
