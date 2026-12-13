package store

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
)

func (k flowResultKey) value(domain, v string, issued bool) string {
	if issued && k.valid(domain, v) {
		return v
	}
	return k.ref(domain, v)
}
func (k flowResultKey) resultCategories(in []string, issued bool) []string {
	out := []string{}
	for _, c := range in {
		if !(issued && k.valid("category", c)) {
			c = k.category(c)
		}
		if c != "" {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
func flowWarnings(values []string) []string {
	out := []string{}
	for _, v := range values {
		switch v {
		case "scope_is_connected_sources", "runtime_window_7_days", "database_family_is_not_table_lineage", "unmatched_service_call", "service_links_window_2_minutes", "invalid_service_call", "unmatched_database_target",
			"json_size_limit", "json_depth_limit", "json_field_limit", "json_dynamic_keys", "json_invalid", "json_read_error", "json_encoding_unsupported", "invalid_trace_context", "invalid_data_fields", "invalid_database_target", "capture_item_limit", "catalog_mapping_missing", "invalid_security_context", "invalid_runtime_context",
			"bounded_source_scope", "classification_candidates_not_statutory_determination", "field_rules_truncated_20", "field_candidates_truncated_20", "ambiguous_database_target", "row_security_filtered_scope", "table_budget_exceeded", "collection_deadline", "unsupported_column_types", "column_budget_exceeded", "no_readable_supported_columns", "column_value_length_limit", "row_limit_reached", "aggregate_permission_denied":
		default:
			v = collector.ProjectTableWarnings([]string{v})[0]
		}
		out = append(out, v)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
func flowSystem(v string) string {
	return resultEnum(v, "postgresql", "mysql", "mariadb", "tidb", "mssql", "microsoft.sql_server", "oracle.db", "oracle", "ibm.db2", "db2", "sqlite", "h2", "mongodb", "redis", "cassandra", "elasticsearch", "cockroachdb", "clickhouse", "opensearch", "snowflake", "dynamodb")
}
func flowRelation(v string) string {
	return resultEnum(v, "declared", "observed", "database_type", "subject_access", "database_target", "service_call")
}
func flowOrigin(v string) string {
	if s := resultEnum(v, "manual", "runtime", "classification", "postgresql", "openapi", "discovery", "discovery_token", "discovery_config"); s != "" {
		return s
	}
	return "historical"
}
func flowRef(v string, width int) string {
	if securityHex(v, width) {
		return v
	}
	return ""
}

func (k flowResultKey) details(e DataFlowEvidence, issued bool) map[string]any {
	if len(e.Details) == 0 {
		return nil
	}
	raw, _ := json.Marshal(e.Details)
	if e.Kind == "catalog_discovery" {
		var in struct {
			System, Database, Schema, Table string
			ClassificationStandard          *classificationstandards.Reference
			Evaluation                      *classificationstandards.Evaluation
			FieldCandidates                 []struct {
				Field string
				Facts struct {
					SensitivityCandidate string
					RuleHits             []collector.DiscoveryHit
				}
			}
		}
		if json.Unmarshal(raw, &in) != nil {
			return nil
		}
		out := map[string]any{"system": flowSystem(in.System), "database": k.value("database", in.Database, issued), "schema": k.value("schema", in.Schema, issued), "table": k.value("table", in.Table, issued)}
		if r := in.ClassificationStandard; r != nil {
			if ref, err := classificationstandards.Select(r.ID, r.LevelCode, r.RuleID, r.StatutoryCategory); err == nil {
				out["classificationStandard"] = ref
			}
		}
		if in.Evaluation != nil {
			out["evaluation"] = catalogEvaluation(*in.Evaluation)
		}
		fields := []map[string]any{}
		for _, f := range in.FieldCandidates[:min(len(in.FieldCandidates), 20)] {
			facts := map[string]any{}
			if c := f.Facts.SensitivityCandidate; c != "" {
				facts["sensitivityCandidate"] = k.resultCategories([]string{c}, issued)[0]
			}
			hits := []collector.DiscoveryHit{}
			for _, h := range f.Facts.RuleHits[:min(len(f.Facts.RuleHits), 20)] {
				if !slices.Contains([]string{"metadata", "source_aggregate", "bounded_customer_sample", "bounded_local_file"}, h.Method) || h.MatchCount <= 0 || h.MatchCount > max(h.ScannedCount, 1) || h.ScannedCount < 0 || h.ScannedCount > 200 || h.RuleVersion < 1 || h.Category == "" {
					continue
				}
				known := slices.ContainsFunc(collector.BuiltinDiscoveryRules(), func(r collector.DiscoveryRule) bool {
					return r.Key == h.RuleKey && r.Category == h.Category && r.Version == h.RuleVersion
				})
				if !known {
					h.RuleKey = k.value("rule", h.RuleKey, issued)
				}
				h.Category = k.resultCategories([]string{h.Category}, issued)[0]
				hits = append(hits, h)
			}
			if len(hits) > 0 {
				facts["ruleHits"] = hits
			}
			if len(facts) > 0 {
				fields = append(fields, map[string]any{"field": k.value("field", f.Field, issued), "facts": facts})
			}
		}
		out["fieldCandidates"] = fields
		return out
	}
	var proof struct {
		ClientSpanRef, ReceiverParentSpanRef, TargetService, CallerBatch, ReceiverBatch, Counting string
		WindowSeconds                                                                             int
	}
	if json.Unmarshal(raw, &proof) != nil || proof.Counting != "two_sided_evidence_not_additive" || proof.WindowSeconds != 120 || !securityHex(proof.ClientSpanRef, 16) || proof.ClientSpanRef != proof.ReceiverParentSpanRef {
		return nil
	}
	return map[string]any{"clientSpanRef": proof.ClientSpanRef, "receiverParentSpanRef": proof.ReceiverParentSpanRef, "targetService": k.value("service", proof.TargetService, issued), "callerBatch": k.value("batch", proof.CallerBatch, issued), "receiverBatch": k.value("batch", proof.ReceiverBatch, issued), "counting": proof.Counting, "windowSeconds": 120}
}
func (k flowResultKey) evidence(items []DataFlowEvidence, issued bool) []DataFlowEvidence {
	out := make([]DataFlowEvidence, 0, len(items))
	for _, e := range items {
		e.Kind = resultEnum(e.Kind, "openapi", "postgresql", "catalog_discovery", "gateway", "otlp")
		if e.SourceID > 0 {
			e.Source = operationsSourceLabel(e.SourceID)
		} else {
			e.Source = k.value("source", e.Source, issued)
		}
		if e.Record != "route" && !numericFlowID(e.Record) {
			e.Record = k.value("record", e.Record, issued)
		}
		e.TraceRef, e.SpanRef = flowRef(e.TraceRef, 32), flowRef(e.SpanRef, 16)
		e.Warnings = flowWarnings(e.Warnings)
		e.Details = k.details(e, issued)
		out = append(out, e)
	}
	return out
}
func (k flowResultKey) graph(g DataFlowGraph, scope DataFlowFilter, issued bool) DataFlowGraph {
	g.Scope = scope
	g.Warnings = flowWarnings(g.Warnings)
	ids := make(map[string]string, len(g.Nodes))
	nodes := make([]DataFlowNode, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		oldID := n.ID
		n.Kind = flowKind(n.Kind)
		n.ID = k.nodeID(oldID, n.Kind)
		if kind, body, ok := strings.Cut(oldID, ":"); issued && ok && kind == n.Kind && k.valid("node/"+kind, body) {
			n.ID = oldID
		}
		ids[oldID] = n.ID
		n.Service = k.value("service", n.Service, issued)
		n.Category = resultEnum(n.Category, "unknown", "business", "personal", "sensitive_personal")
		n.BusinessLevel = resultEnum(n.BusinessLevel, "unknown", "internal", "confidential")
		n.StatutoryCategory = resultEnum(n.StatutoryCategory, "unknown", "general", "important", "core")
		n.Categories = k.resultCategories(n.Categories, issued)
		n.Evidence = k.evidence(n.Evidence, issued)
		switch n.Kind {
		case "application":
			n.Label = n.Service
		case "api":
			method, route, _ := strings.Cut(n.Label, " ")
			method = resultEnum(method, "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE")
			if method == "" {
				method = "API"
			}
			var ref string
			if issued && k.valid("route", strings.TrimPrefix(route, "/")) {
				ref = strings.TrimPrefix(route, "/")
			} else {
				ref = k.ref("route", route)
			}
			n.Label = method + " /" + ref
		case "table":
			n.Label = fmt.Sprintf("资产 #%d", n.AssetID)
		case "database_type":
			n.Label = flowSystem(strings.TrimSuffix(n.Label, "（类型级）")) + "（类型级）"
		case "subject":
			n.Label = "去标识主体 " + strings.TrimPrefix(n.ID, "subject:")[:min(12, len(strings.TrimPrefix(n.ID, "subject:")))]
		default:
			n.Label = n.ID
		}
		if t := n.Target; t != nil {
			n.Target = &DataFlowTableTarget{CatalogKey: k.value("catalog-key", t.CatalogKey, issued), System: flowSystem(t.System), Source: k.value("source", t.Source, issued), Database: k.value("database", t.Database, issued), Schema: k.value("schema", t.Schema, issued), Table: k.value("table", t.Table, issued)}
		}
		nodes = append(nodes, n)
	}
	g.Nodes = nodes
	edges := make([]DataFlowEdge, 0, len(g.Edges))
	for _, e := range g.Edges {
		from, to := ids[e.From], ids[e.To]
		if from == "" || to == "" {
			continue
		}
		e.From, e.To = from, to
		if flowRelation(e.Relation) == "" {
			e.Relation = k.value("relation", e.Relation, issued)
		}
		e.ID = flowID(from, to, e.Relation)
		e.Categories = k.resultCategories(e.Categories, issued)
		e.Evidence = k.evidence(e.Evidence, issued)
		edges = append(edges, e)
	}
	g.Edges = edges
	slices.SortFunc(g.Nodes, func(a, b DataFlowNode) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(g.Edges, func(a, b DataFlowEdge) int { return cmp.Compare(a.ID, b.ID) })
	g.Summary = summarizeDataFlow(g)
	if s := g.SnapshotStatus; s != nil {
		status := *s
		status.Status = resultEnum(s.Status, "ready", "error")
		status.Error = resultEnum(s.Error, "capture_failed", "capture_busy", "graph_limit")
		if status.Error == "" && status.Status == "error" {
			status.Error = "capture_failed"
		}
		g.SnapshotStatus = &status
	}
	return g
}
