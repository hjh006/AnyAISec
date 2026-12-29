-- Each row defines one post-126 relation. The API also accepts machine routes.
-- s/i/u/d are table privileges. c is UPDATE on the one named column for
-- a bounded write or the column-level UPDATE grant needed by SELECT FOR SHARE.
SELECT * FROM (VALUES
    -- name                                 identity api      worker  ingest   column
    ('ai_verification_plans',               true,    'siu',   'su',    'sc',   'receipt_due_at'),
    ('ai_verification_runs',                true,    'siud',  'siud',  's',    ''),
    ('ai_verification_origins',             false,   'si',    'sicd',  '',     'run_id'),
    ('ai_verification_pack_reviews',        false,   'si',    's',     '',     ''),
    ('security_work_items',                 true,    'siud',  'siud',  'siud', ''),
    ('security_work_events',                true,    'si',    'si',    'si',   ''),
    ('ai_verification_work',                false,   'si',    'si',    '',     ''),
    ('classification_model_releases',       true,    'sic',   '',      'sc',   'id'),
    ('classification_model_reviews',        false,   'si',    '',      's',    ''),
    ('classification_model_rollouts',       true,    'siu',   '',      'su',   ''),
    ('ai_behavior_labels',                  true,    'siu',   's',     '',     ''),
    ('ai_verification_graphs',              false,   'si',    'si',    '',     ''),
    ('ai_verification_exports',             true,    'si',    '',      '',     ''),
    ('ai_data_links',                       true,    'siu',   'scd',   '',     'id'),
    ('ai_component_inventories',            true,    'sid',   'scd',   '',     'id'),
    ('transfer_domains',                    true,    'siu',   'scd',   'sc',   'id'),
    ('transfer_observations',               false,   'si',    'scd',   'si',   'event_id'),
    ('control_receipt_history',             false,   'si',    '',      'si',   ''),
    ('endpoint_replay_ack',                 false,   'si',    '',      'si',   ''),
    ('endpoint_browser_trials',             true,    'sid',   'sd',    '',     ''),
    ('aidr_signals',                        true,    's',     'scd',   'si',   'id'),
    ('tracewing_plans',                     true,    'siu',   'su',    '',     ''),
    ('tracewing_investigations',            true,    'siu',   'sicd',  '',     'id'),
    ('spear_guards',                        true,    'su',    'sud',   'sic',  'restricted_at'),
    ('spear_endpoint_receipts',             false,   's',     'siu',   '',     '')
) AS profile(name,has_id,api,worker,ingest,update_column)
