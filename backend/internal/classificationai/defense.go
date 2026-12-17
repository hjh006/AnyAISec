package classificationai

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
)

// DefenseAdvice is plain text. No command, HTML, link or action is interpreted
// by the client. Keep names, questions, secrets and event data out of the wire format.
type DefenseAdvice struct {
	Summary   string `json:"summary"`
	NextCheck string `json:"nextCheck"`
}

func (m *Manager) AdviseDefense(ctx context.Context, profile Profile, intent string, counts map[string]int64) (DefenseAdvice, error) {
	if !slices.Contains([]string{"sensitive", "permissions", "knowledge", "benign", "impact", "quality", "overview", "plan"}, intent) || len(counts) == 0 {
		return DefenseAdvice{}, ErrMetadata
	}
	for key, value := range counts {
		if value < 0 || !slices.Contains([]string{"applications", "attempted", "classified", "confidential", "versionConflicts", "toolConflicts", "modelConflicts", "unmatchedExecutions", "unmatchedSensitive", "highImpactTools", "flaggedApplications", "observerSignals", "scans", "storageSignals", "documents", "documentGaps", "benign", "signalTypes", "reviewedCases", "credentials", "reservations", "activeTasks", "activeCases", "activeHolds", "batches", "failed", "accepted", "checked", "duplicates", "limited", "unhealthy", "priority", "hits", "verifiedDenials", "reportedDenials", "criticalCases", "unverifiedHolds"}, key) {
			return DefenseAdvice{}, ErrMetadata
		}
	}
	encoded, _ := json.Marshal(struct {
		Intent string           `json:"intent"`
		Counts map[string]int64 `json:"counts"`
	}{intent, counts})
	const prompt = `你是只读的 AI 安全运营复核员。输入仅为被授权的一组计数和一个问题类型。请用中文指出最应该复核的信号、证据局限，以及一项可行的人工复测方法。sensitive 和 quality 对应近 24 小时，benign 是近 7 天人工结论，impact 为当前凭据与近 24 小时预留次数，knowledge 按每个应用与资料的引用关系统计配置缺口及近 24 小时观测，unmatchedExecutions 和 unmatchedSensitive 为无法归入当前应用的执行及其中的敏感回执，permissions 是当前应用的授权配置，overview 和 plan 用于预警与复测。不要猜测身份、未提供的统计量、时段、损失或责任。配置风险不能证明越权，观测信号不能证明拦截，预留次数不能证明实际调用，高影响工具不能证明滥用。不得提出直接执行命令、自动更改策略或发送数据。只返回 JSON 对象，键为 summary 和 nextCheck，各为 180 个字以内的纯文本字符串。`
	text, err := m.assessmentText(ctx, profile, prompt, encoded)
	if err != nil {
		return DefenseAdvice{}, err
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	var out DefenseAdvice
	if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF || !boundedText(out.Summary, 180, false) || !boundedText(out.NextCheck, 180, false) ||
		(profile.APIKey != "" && (strings.Contains(out.Summary, profile.APIKey) || strings.Contains(out.NextCheck, profile.APIKey))) ||
		strings.ContainsAny(out.Summary+out.NextCheck, "<>") || strings.Contains(out.Summary+out.NextCheck, "://") {
		return DefenseAdvice{}, ErrResponse
	}
	return out, nil
}
