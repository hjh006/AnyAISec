package store

import (
	"fmt"
	"slices"
)

// operationsSourceLabel identifies the registered source without copying its
// administrator-supplied name into a result or acknowledgement.
func operationsSourceLabel(id int64) string {
	if id <= 0 {
		return ""
	}
	return fmt.Sprintf("来源 #%d", id)
}

// Stored rows predate source-side pseudonyms. Their database IDs can be
// disclosed as evidence references without disclosing the original payload.
func operationsEventView(e OperationsSecurityEvent) OperationsSecurityEvent {
	e.Transfer = nil
	e.Source = operationsSourceLabel(e.SourceID)
	if !nativeEventID.MatchString(e.EventID) {
		e.EventID = fmt.Sprintf("operations-event:%d", e.ID)
	}
	if !nativeEventRule.MatchString(e.Rule) {
		e.Rule = "registered_rule"
	}
	publicExport := e.Rule == "wazuh:scarlet.public_export.v1" && e.Service == "Scarlet Wazuh Export" && e.Method == "GET" && e.Route == "/api/export"
	if !publicExport {
		if !eventServiceRef.MatchString(e.Service) {
			e.Service = ""
		}
		if !eventRouteRef.MatchString(e.Route) {
			e.Route = ""
		}
	}
	e.Method = resultEnum(e.Method, "GET", "PUT", "POST", "DELETE", "OPTIONS", "HEAD", "PATCH", "TRACE")
	e.Category = resultEnum(e.Category, operationsEventCategories...)
	e.Severity = resultEnum(e.Severity, operationsEventSeverities...)
	e.Outcome = resultEnum(e.Outcome, "observed", "activity", "cleared")
	e.CheckStatus = reportCheckStatus(e.CheckStatus)
	if c := e.DataContext; c != nil {
		switch {
		case c.Validate() != nil:
			e.DataContext = nil
		case c.DestinationDomain != "" && !eventDomainRef.MatchString(c.DestinationDomain):
			clone := *c
			clone.DestinationDomain = fmt.Sprintf("event-%d.invalid", e.ID)
			e.DataContext = &clone
		}
	}
	return e
}

// Host rule labels may already have been rendered when the check was created.
func operationsPublicRuleLabel(rule string) string {
	if nativeEventRule.MatchString(rule) || slices.Contains([]string{
		"主机防护状态疑似篡改", "内核安全模块未启用", "主机防护降级", "内核凭据异常", "监测到文件以写入模式打开", "主机防护信号",
	}, rule) {
		return OperationsRuleLabel(rule)
	}
	return "已登记的安全规则"
}
