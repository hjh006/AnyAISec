package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// A workspace-wide read model. Counts are computed over all authorized rows,
// not the first page of a source list. No names, credentials or input samples.
type AutomationStatus struct {
	Actions           []AutomationAction  `json:"actions"`
	AutomaticRecovery int                 `json:"automaticRecovery"`
	ManualAttention   int                 `json:"manualAttention"`
	AIMonitor         AIMonitor           `json:"aiMonitor"`
	AsOf              time.Time           `json:"asOf"`
	Channels          []AutomationChannel `json:"channels"`
	Attention         int                 `json:"attention"`
	DefaultPlan       DiscoveryPlan       `json:"defaultPlan"`
}

type AutomationChannel struct {
	Listening             int        `json:"listening"`
	ListeningTargetIDs    []int64    `json:"listeningTargetIds,omitempty"`
	Kind                  string     `json:"kind"`
	Label                 string     `json:"label"`
	Guidance              string     `json:"guidance"`
	Total                 int        `json:"total"`
	Limited               int        `json:"limited"`
	Healthy               int        `json:"healthy"`
	Pending               int        `json:"pending"`
	Paused                int        `json:"paused"`
	Stale                 int        `json:"stale"`
	Failed                int        `json:"failed"`
	AuthorizationRequired int        `json:"authorizationRequired"`
	Attention             int        `json:"attention"`
	LastObservedAt        *time.Time `json:"lastObservedAt,omitempty"`
}

func (s *Store) AutomationStatus(ctx context.Context, ws, actor int64) (AutomationStatus, error) {
	out := AutomationStatus{Actions: []AutomationAction{}}
	out.Channels = []AutomationChannel{
		{Kind: "discovery", Label: "数据库与文件发现", Guidance: "配置授权范围，客户侧启动 discovery-agent。由平台调度采集、复扫和重试。"},
		{Kind: "inventory", Label: "资产与权限采集", Guidance: "在客户侧运行 agent。默认每 15 分钟采集一次，超过一天没有观测需核对。CMDB 冲突须复核人工确认值。"},
		{Kind: "application", Label: "应用事实", Guidance: "在客户侧配置只读接口和资产映射，运行 application-agent。默认每分钟获取一次。"},
		{Kind: "runtime", Label: "运行时观察", Guidance: "监听中表示接收器在线但近期无活动，不作为业务观测。检查客户侧遥测投递和覆盖范围。"},
		{Kind: "operations", Label: "安全事件", Guidance: "检查事件桥和终端节点。制品按采集周期判断活跃度，存在发现或校验不一致时请复核制品结果。其他来源一天无事件时核对连接。"},
		{Kind: "agents", Label: "AI 智能体盘点", Guidance: "按批准的命名空间定期投影工作负载清单，七天没有更新需复核。"},
		{Kind: "gateway", Label: "AI 网关", Guidance: "检查客户侧网关心跳和策略同步。节点需在 90 秒内报告健康状态。"},
		{Kind: "ai_receipts", Label: "AI 应用执行回执", Guidance: "请核对当前发布版本与来源授权，检查近七天是否产生真实执行回执。"},
		{Kind: "assessment", Label: "评估事实刷新", Guidance: "系统按指定周期获取关联事实，已触发的重新评估保留人工复核。"},
		{Kind: "reports", Label: "报告归档", Guidance: "由负责人确认统计范围和时区，系统按日、周或月归档。"},
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		if e := tx.QueryRow(ctx, "SELECT now()").Scan(&out.AsOf); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, automationHealthCounts, ws)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var a AutomationAction
			var observed *time.Time
			if e = rows.Scan(&a.Kind, &a.Reason, &a.Count, &observed, &a.TargetIDs, &a.NextAttemptAt); e != nil {
				return e
			}
			if e = out.addSignals(a, observed); e != nil {
				return e
			}
		}
		if e = rows.Err(); e != nil {
			return e
		}
		out.AIMonitor, e = readAIMonitor(ctx, tx, ws)
		return e
	})
	if err != nil {
		return AutomationStatus{}, storeError(err)
	}
	out.AsOf = out.AsOf.UTC()
	out.DefaultPlan, err = PreviewDiscoverySchedule(out.AsOf, DefaultDiscoveryMinutes, DiscoverySchedule{})
	return out, err
}

// Each row contributes to exactly one state. Only numeric record IDs and
// fixed result codes can reach the status response. Private node names,
// customer paths, upstream errors and user-provided identifiers stay out.
const automationHealthCounts = `WITH owners AS (
    SELECT user_id FROM plume.memberships WHERE workspace_id=$1 AND role='owner'
), signals(kind,reason,observed,target_id,retry_at) AS (
    SELECT 'discovery',CASE
        WHEN NOT d.enabled THEN 'paused'
        WHEN d.created_by NOT IN (SELECT user_id FROM owners) THEN 'authorization_required'
        WHEN d.worker_failures>0 THEN CASE WHEN d.worker_failures<=3 AND d.worker_retry_at>=now()-interval '3 minutes' THEN 'worker_retry' ELSE 'worker_failed' END
        WHEN d.lease_until>now() THEN 'pending'
        WHEN d.next_run_at<now()-interval '3 minutes' AND (d.last_contact_at IS NULL OR d.last_contact_at<now()-interval '3 minutes') THEN 'agent_offline'
        WHEN r.id IS NULL OR r.source_revision<>d.revision OR d.rules_pending THEN 'pending'
        WHEN r.status<>'success' OR r.mode<>'collect' THEN CASE
            WHEN r.mode='test' THEN 'test_failed'
            WHEN r.error_code IN ('rules_unavailable','upstream_stale','result_limit','configuration_required','scope_denied') THEN r.error_code
            WHEN d.consecutive_failures BETWEEN 1 AND 3 AND d.next_run_at>=now()-interval '3 minutes' THEN 'collection_retry'
            ELSE 'collection_failed' END
        WHEN r.observed_at<=now()-make_interval(mins=>greatest(d.interval_minutes*3,60)) THEN 'discovery_expired'
        WHEN r.changes->>'coverageLimited'='true' THEN 'coverage_limited'
        WHEN d.file_offset>0 THEN 'pending'
        ELSE 'healthy' END,CASE WHEN r.source_revision=d.revision THEN r.observed_at END,d.id,
        CASE WHEN d.worker_failures>0 THEN d.worker_retry_at ELSE d.next_run_at END
    FROM plume.discovery_sources d LEFT JOIN plume.discovery_runs r ON r.workspace_id=d.workspace_id AND r.source_id=d.id AND r.id=d.latest_run_id
    WHERE d.workspace_id=$1
    UNION ALL
    SELECT 'inventory',CASE
        WHEN j.provider='cmdb' AND j.actor_id NOT IN (SELECT user_id FROM owners) THEN 'authorization_required'
        WHEN j.actor_id NOT IN (SELECT user_id FROM plume.memberships WHERE workspace_id=$1 AND role IN ('owner','operator')) THEN 'authorization_required'
        WHEN mp.job_id IS NOT NULL THEN 'paused'
        WHEN r.status='error' THEN 'inventory_failed'
        WHEN coalesce(r.observed_at,j.customer_bound_at,j.created_at)<now()-interval '1 day' THEN 'inventory_expired'
        WHEN j.provider='cmdb' AND r.code='stale_observation' THEN 'inventory_expired'
        WHEN r.cmdb_conflict_count>0 THEN 'cmdb_conflict'
        WHEN r.status='skipped' AND r.code='unchanged' THEN 'healthy'
        WHEN r.status='skipped' OR r.status IS NULL THEN 'pending' ELSE 'healthy' END,r.observed_at,j.id,NULL
    FROM plume.automation_jobs j LEFT JOIN plume.managed_postgres_jobs mp ON mp.job_id=j.id
    LEFT JOIN LATERAL (SELECT status,code,observed_at,cmdb_conflict_count FROM plume.automation_runs WHERE job_id=j.id AND (j.customer_bound_at IS NULL OR created_at>=j.customer_bound_at) ORDER BY id DESC LIMIT 1) r ON true
    WHERE j.workspace_id=$1 AND j.revoked_at IS NULL
    UNION ALL
    SELECT 'application',CASE
        WHEN s.actor_id NOT IN (SELECT user_id FROM owners) THEN 'authorization_required'
        WHEN b.status='error' THEN 'application_failed'
        WHEN coalesce(b.observed_at,s.created_at)<now()-make_interval(mins=>s.max_age_minutes) THEN 'application_expired'
        WHEN b.observed_at IS NULL THEN 'pending' ELSE 'healthy' END,b.observed_at,s.id,NULL
    FROM plume.application_sources s LEFT JOIN plume.application_batches b ON b.workspace_id=s.workspace_id AND b.source_id=s.id AND b.id=s.latest_batch_id
    WHERE s.workspace_id=$1 AND s.revoked_at IS NULL
    UNION ALL
    SELECT 'runtime',CASE
        WHEN actor_id NOT IN (SELECT user_id FROM owners) THEN 'authorization_required'
        WHEN listener_at>now()-interval '3 minutes' AND listener_blocked THEN 'delivery_blocked'
        WHEN listener_at<=now()-interval '3 minutes' AND coalesce(last_seen,created_at)<=now()-interval '3 minutes' THEN 'listener_offline'
        WHEN listener_at>now()-interval '3 minutes' AND NOT require_activity AND (last_seen IS NULL OR last_seen<now()-interval '1 day') THEN 'listening'
        WHEN coalesce(last_seen,created_at)<now()-interval '1 day' THEN 'runtime_idle'
        WHEN last_seen IS NULL THEN 'pending' ELSE 'healthy' END,last_seen,id,NULL
    FROM plume.runtime_security_sources WHERE workspace_id=$1 AND revoked_at IS NULL
    UNION ALL
    SELECT 'operations',CASE
        WHEN ` + retiredPostgresControl + ` THEN 'paused'
        WHEN o.actor_id NOT IN (SELECT user_id FROM owners) THEN 'authorization_required'
        WHEN c.failed THEN 'artifact_failed'
        WHEN c.stale THEN 'artifact_expired'
        WHEN c.issue THEN 'artifact_findings'
        WHEN o.listener_at>now()-interval '3 minutes' AND o.listener_blocked THEN 'delivery_blocked'
        WHEN o.listener_at<=now()-interval '3 minutes' AND coalesce(o.last_seen,o.created_at)<=now()-interval '3 minutes' THEN 'listener_offline'
        WHEN c.last_checked IS NULL AND o.listener_at>now()-interval '3 minutes' AND NOT o.require_activity AND (o.last_seen IS NULL OR o.last_seen<now()-interval '1 day') THEN 'listening'
        WHEN c.last_checked IS NULL AND coalesce(o.last_seen,o.created_at)<now()-interval '1 day' THEN 'operations_idle'
        WHEN o.last_seen IS NULL AND c.last_checked IS NULL THEN 'pending' ELSE 'healthy' END,greatest(o.last_seen,c.last_checked),o.id,NULL
    FROM plume.operations_sources o LEFT JOIN LATERAL (
        SELECT max(a.checked_at) AS last_checked,bool_or(a.status='error') AS failed,
           bool_or(` + artifactStaleSQL + `) AS stale,bool_or(a.status IN ('mismatch','findings')) AS issue
        FROM plume.artifact_checks a WHERE a.workspace_id=o.workspace_id AND a.source_id=o.id
    ) c ON true
    WHERE o.workspace_id=$1 AND o.revoked_at IS NULL
    UNION ALL
    SELECT 'agents',CASE
        WHEN k.created_by NOT IN (SELECT user_id FROM owners) OR k.result_protocol<>2 THEN 'authorization_required'
        WHEN coalesce(i.observed_at,k.created_at)<=now()-interval '7 days' THEN 'inventory_agents_expired'
        WHEN i.observed_at IS NULL THEN 'pending' ELSE 'healthy' END,i.observed_at,NULL,NULL
    FROM plume.ai_agent_kubernetes_sources k LEFT JOIN plume.ai_agent_inventory_sources i USING(workspace_id,source_id)
    WHERE k.workspace_id=$1 AND k.revoked_at IS NULL
    UNION ALL
    SELECT 'gateway',CASE
        WHEN last_seen_at<=now()-interval '90 seconds' THEN 'gateway_expired'
        WHEN last_seen_at>now() OR status<>'healthy' THEN 'gateway_failed' ELSE 'healthy' END,last_seen_at,NULL,NULL
    FROM plume.ai_gateway_nodes WHERE workspace_id=$1
    UNION ALL
    SELECT 'ai_receipts',CASE
        WHEN s.created_by NOT IN (SELECT user_id FROM owners) OR s.catalog_digest IS DISTINCT FROM c.published_digest THEN 'authorization_required'
        WHEN coalesce(s.last_observed_at,s.created_at)<now()-interval '7 days' THEN 'receipts_expired'
        WHEN s.last_observed_at IS NULL OR s.receipt_count=0 THEN 'pending' ELSE 'healthy' END,s.last_observed_at,s.id,NULL
    FROM plume.ai_security_runtime_sources s LEFT JOIN plume.ai_security_configurations c USING(workspace_id)
    WHERE s.workspace_id=$1 AND s.revoked_at IS NULL
    UNION ALL
    SELECT 'assessment',CASE
        WHEN worker_failures>0 THEN CASE WHEN worker_failures<=3 AND worker_retry_at>=now()-interval '3 minutes' THEN 'worker_retry' ELSE 'worker_failed' END
        WHEN reassessment_pending THEN 'reassessment_required'
        WHEN stale THEN 'assessment_expired'
        WHEN next_refresh_at<now()-interval '5 minutes' THEN 'worker_overdue'
        WHEN t.assessment_id IS NOT NULL AND a.status='submitted' THEN 'reassessment_review'
        WHEN t.assessment_id IS NOT NULL THEN 'reassessment_draft'
        WHEN facts_refreshed_at IS NULL THEN 'pending' ELSE 'healthy' END,facts_refreshed_at,id,worker_retry_at
    FROM plume.assessments a LEFT JOIN plume.assessment_reassessment_tasks t ON t.successor_id=a.id AND t.state='pending'
    WHERE a.workspace_id=$1 AND next_refresh_at IS NOT NULL
     AND NOT EXISTS(SELECT 1 FROM plume.assessment_reassessment_tasks old WHERE old.assessment_id=a.id AND old.successor_id IS NOT NULL)
    UNION ALL
    SELECT 'reports',CASE WHEN NOT s.enabled THEN 'paused'
        WHEN s.created_by NOT IN (SELECT user_id FROM owners) THEN 'authorization_required'
        WHEN s.worker_failures>0 THEN CASE WHEN s.worker_failures<=3 AND s.worker_retry_at>=now()-interval '3 minutes' THEN 'worker_retry' ELSE 'worker_failed' END
        WHEN s.next_run_at<now()-interval '5 minutes' THEN 'worker_overdue'
        WHEN s.last_report_id IS NULL THEN 'pending' ELSE 'healthy' END,r.created_at,s.id,s.worker_retry_at
    FROM plume.operations_report_schedules s LEFT JOIN plume.operations_investigation_reports r ON r.workspace_id=s.workspace_id AND r.id=s.last_report_id
    WHERE s.workspace_id=$1
)
SELECT kind,reason,count(*),max(observed),(array_agg(target_id ORDER BY target_id) FILTER (WHERE target_id IS NOT NULL
    AND reason NOT IN ('paused','healthy','pending')))[1:50],min(retry_at)
FROM signals GROUP BY kind,reason ORDER BY kind,reason`
