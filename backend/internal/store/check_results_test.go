package store

import (
	"strings"
	"testing"
)

func TestCheckEvidenceTextRemovesPrivateMachineSummaryBeforeStorage(t *testing.T) {
	const private = "private-check-source-fixture"
	for _, tc := range []struct{ source, record, summary, wantRecord, wantSummary string }{
		{"API 运行时自动复测", "来源 #1 · OpenAPI 扫描 #2 · 批次 " + strings.Repeat("a", 64), "整改后，同一来源观测到 GET /" + private + " 返回 HTTP 410。", "来源 #1 · OpenAPI 扫描 #2 · 批次 " + strings.Repeat("a", 64), "复测返回 HTTP 410。"},
		{"API 运行时自动观测", private, private, "recorded", "策略观测"},
		{"安全事件集成", "operations-event:15", "来源声明 " + private + " · 规则 shirudo:status:tampered · 类别 " + private, "operations-event:15", "来源声明 · 规则 主机防护状态疑似篡改"},
		{aiRuntimeEvidenceSource, "runtime-receipt:12", private, "runtime-receipt:12", aiRuntimeEvidenceSource + " · observation"},
		{"manual", private, private, "manual", "observation"},
	} {
		_, record, summary := checkEvidenceText("observation", tc.source, tc.record, tc.summary, nil)
		if record != tc.wantRecord || summary != tc.wantSummary || strings.Contains(record+summary, private) {
			t.Fatal("incorrect source result for", tc.source)
		}
		_, againRecord, againSummary := checkEvidenceText("observation", tc.source, record, summary, nil)
		if againRecord != record || againSummary != summary {
			t.Fatal("reading a newly written result changed it for", tc.source)
		}
	}
}
