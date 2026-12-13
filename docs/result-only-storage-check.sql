-- 在独立的 PostgreSQL 连接中执行。仅统计旧格式候选，命中不代表原文一定敏感。
-- 只检查列出的路径，不返回业务字段、账号、工作区标识或密钥。
BEGIN READ ONLY;
SET LOCAL statement_timeout = '30s';

SELECT '活动用途' AS area, count(*) AS scanned,
       count(*) FILTER (WHERE purpose NOT IN ('', 'unknown', '已登记')
                         AND purpose !~ '^~[A-Za-z0-9_-]{38}$') AS candidates
FROM plume.activities
UNION ALL
SELECT '活动历史', count(*), count(*) FILTER (
    WHERE before_snapshot->>'name' !~ '^~[A-Za-z0-9_-]{38}$'
       OR after_snapshot->>'name' !~ '^~[A-Za-z0-9_-]{38}$')
FROM plume.activity_changes
UNION ALL
SELECT '评估活动快照或冻结报告', count(*), count(*) FILTER (
    WHERE coalesce(activity_snapshot->>'purpose','') <> ''
       OR coalesce(frozen_report->'activity'->>'purpose','') <> '')
FROM plume.assessments
UNION ALL
SELECT '评估事件快照', count(*), count(*) FILTER (
    WHERE coalesce(snapshot#>>'{activity,purpose}', '') <> ''
       OR coalesce(snapshot#>>'{activity,name}', '') <> ''
       OR coalesce(snapshot->>'creator', '') <> '')
FROM plume.assessment_events
UNION ALL
SELECT '历史分类变更前依据', count(*), count(*) FILTER (WHERE previous_basis <> '')
FROM plume.asset_classification_history
UNION ALL
SELECT '旧版数据流快照', count(*), count(*) FILTER (WHERE result_protocol = 0)
FROM plume.data_flow_snapshots
UNION ALL
SELECT '报告内分类说明或活动名', count(*), count(*) FILTER (
    WHERE EXISTS (SELECT FROM jsonb_array_elements(report->'checks') c
                  WHERE coalesce(c#>>'{classification,asset,classificationBasis}', '') <> ''
                     OR coalesce(c#>>'{classification,asset,description}', '') <> ''
                     OR coalesce(c#>>'{check,activity,name}', '') <> ''))
FROM plume.automation_report_archives WHERE status = 'ready'
UNION ALL
SELECT '巡检表和列注释', count(*), count(*) FILTER (
    WHERE coalesce(inspection->>'comment','') <> ''
       OR EXISTS (SELECT FROM jsonb_array_elements(inspection->'columns') col
                  WHERE coalesce(col->>'comment','') <> ''))
FROM plume.postgres_asset_inspections
UNION ALL
SELECT '人工分类依据', count(*), count(*) FILTER (
    WHERE classification_basis NOT IN ('','人工确认分类分级','已登记分类依据'))
FROM plume.assets WHERE classification_origin = 'manual'
UNION ALL
SELECT '人工分类历史依据', count(*), count(*) FILTER (
    WHERE basis NOT IN ('','人工确认分类分级','已登记分类依据'))
FROM plume.asset_classification_history WHERE origin = 'manual'
UNION ALL
SELECT '包含来源名称的自动分类说明', count(*), count(*) FILTER (
    WHERE classification_basis LIKE '依据%对来源%的受限内容格式统计识别属性%')
FROM plume.assets WHERE classification_origin = 'automatic'
UNION ALL
SELECT '分类目录说明', count(*), count(*) FILTER (
    WHERE description <> '' AND description !~ '^~[A-Za-z0-9_-]{38}$')
FROM plume.classification_taxonomy
UNION ALL
SELECT '分类发布', count(*), count(*) FILTER (
    WHERE title <> '分类分级结果' OR note <> '')
FROM plume.classification_publications
UNION ALL
SELECT '网络关联', count(*), count(*) FILTER (
    WHERE configuration->>'site' !~ '^~[A-Za-z0-9_-]{38}$')
FROM plume.security_network_bindings
UNION ALL
SELECT '网络变更', count(*), count(*) FILTER (
    WHERE proposal->>'reason' <> '网络关联变更申请' OR review_note NOT IN ('', status))
FROM plume.security_network_changes
UNION ALL
SELECT '旧终端心跳', count(*), count(*) FILTER (WHERE NOT heartbeat ? 'capabilityBindings')
FROM plume.endpoint_devices
UNION ALL
SELECT '终端策略理由', count(*), count(*) FILTER (WHERE body->>'reason' <> 'endpoint_policy_request')
FROM plume.endpoint_channel_policies;

-- 规则正文应移到客户节点。此检查只统计旧版候选，不输出规则或名称。
SELECT '旧版发现规则参数' AS area, count(*) AS scanned, count(*) FILTER (
    WHERE name <> rule_key OR expression <> '' OR dictionary <> '[]'::jsonb) AS candidates
FROM plume.discovery_rule_versions;

-- 目录历史通常较大，单独限时。仅输出计数。
SET LOCAL statement_timeout = '180s';
SELECT '目录历史观察值' AS area, count(*) AS scanned, count(*) FILTER (
    WHERE (metadata->'observed') ?| ARRAY['comment','description','sharingRecipients','permissions','constraints','lineage']) AS candidates
FROM plume.catalog_history;
SELECT '目录分类来源、注释和规则原文' AS area, count(*) AS scanned, count(*) FILTER (
    WHERE assessment->>'source' <> '' OR assessment->>'database' <> ''
       OR assessment->>'schema' <> '' OR assessment->>'table' <> ''
       OR jsonb_path_exists(assessment, '$.fields[*].comment ? (@ != "")')
       OR jsonb_path_exists(assessment, '$.appliedRules[*].expression ? (@ != "")')
       OR jsonb_path_exists(assessment, '$.appliedRules[*].dictionary ? (@ != null)')) AS candidates
FROM plume.catalog_classification_assessments;

COMMIT;
