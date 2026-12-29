package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Prices and token bounds are validated so these products cannot overflow int64.
func gatewayCost(tokens, price int64) int64 {
	whole := tokens * (price / 1_000_000)
	remainder := tokens * (price % 1_000_000)
	return whole + (remainder+999_999)/1_000_000
}

func gatewayDigest(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func (s *Store) ResolveGateway(ctx context.Context, in GatewayResolveInput) (out GatewayIdentity, err error) {
	if !gatewayText(in.WorkspaceSlug, 128) || !gatewayHash.MatchString(in.TokenHash) {
		return out, ErrInvalid
	}
	var refused bool
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var ws int64
		if e := tx.QueryRow(ctx, `SELECT c.workspace_id,c.id,c.application_id FROM plume.ai_gateway_credentials c JOIN plume.workspaces w ON w.id=c.workspace_id WHERE w.slug=$1 AND c.token_hash=$2 AND c.enabled AND (c.expires_at IS NULL OR c.expires_at>clock_timestamp()) FOR SHARE OF c`, in.WorkspaceSlug, in.TokenHash).Scan(&ws, &out.CredentialID, &out.ApplicationID); e != nil {
			if errors.Is(e, pgx.ErrNoRows) {
				return ErrForbidden
			}
			return e
		}
		if e := checkNodeAuthority(ctx, tx, ws, "gateway"); e != nil {
			return e
		}
		if e := tenantAccepting(ctx, tx, ws); e != nil {
			return e
		}
		cfg, e := gatewayConfig(ctx, tx, ws, "")
		if e != nil {
			return e
		}
		if !cfg.Enabled {
			return ErrForbidden
		}
		if refused, e = witnessDefenseHold(ctx, tx, ws, out.CredentialID); e != nil || refused {
			// Commit only the witness before returning an unconditional denial.
			return e
		}
		access, e := spearForCredential(ctx, tx, ws, out.CredentialID)
		if e != nil {
			return e
		}
		if access.level >= 2 {
			refused = true
			return access.witness(ctx, tx, ws)
		}
		out.SpearRequestKey = access.key
		if out.RepairRevision, e = defenseRepairRevision(ctx, tx, ws, out.CredentialID, cfg.Revision); e != nil {
			return e
		}
		if access.level == 1 {
			out.RepairRevision = access.id
		}
		for _, a := range cfg.Applications {
			if a.ID == out.ApplicationID && a.Enabled {
				// Discovery and every output-release authentication use the database
				// clock, even when a node's local clock trails a catalog lease.
				check := gatewaygovernance.TaskCheckInput{CatalogDigest: cfg.CatalogDigest, ApplicationID: a.ID, PrincipalID: a.PrincipalID}
				if in.ModelDiscovery {
					check.Kind = "model_discovery"
				}
				policy, e := gatewayCurrentCatalogPolicy(ctx, tx, ws, check, false)
				if e != nil {
					return e
				}
				out.PrincipalID = a.PrincipalID
				out.RequireTask = a.RequireTask
				out.ConfigRevision = cfg.Revision
				out.ToolIDs = append([]string{}, a.ToolIDs...)
				if policy.registered {
					out.ToolIDs = slices.DeleteFunc(out.ToolIDs, func(id string) bool { return !slices.Contains(policy.toolIDs, id) })
				}
				if access.level == 1 {
					out.ToolIDs = []string{}
				}
				out.CatalogDigest = cfg.CatalogDigest
				out.Fallbacks = map[string][]string{}
				out.OpenModelIDs = []string{}
				modelIDs := []string{}
				if in.ModelDiscovery {
					out.ModelIDs = &modelIDs
				}
				healthRows, healthErr := tx.Query(ctx, `SELECT provider_id FROM plume.ai_gateway_route_health WHERE workspace_id=$1 AND open_until>clock_timestamp()`, ws)
				if healthErr != nil {
					return healthErr
				}
				openProviders := map[string]bool{}
				for healthRows.Next() {
					var id string
					if healthErr = healthRows.Scan(&id); healthErr != nil {
						healthRows.Close()
						return healthErr
					}
					openProviders[id] = true
				}
				healthErr = healthRows.Err()
				healthRows.Close()
				if healthErr != nil {
					return healthErr
				}
				for _, p := range cfg.Providers {
					if p.Enabled && slices.Contains(a.ModelIDs, p.ModelID) {
						if in.ModelDiscovery && p.ResponseFormat == "openai_chat" {
							model, listed := policy.chatModels[p.ModelID]
							upstream := model.UpstreamModel
							if upstream == "" {
								upstream = model.ID
							}
							if !policy.registered || listed && p.Provider == model.Provider && p.Region == model.Region && p.UpstreamModel == upstream {
								modelIDs = append(modelIDs, p.ModelID)
							}
						}
						out.Fallbacks[p.ModelID] = append([]string{}, p.FallbackModelIDs...)
						if openProviders[p.ID] {
							out.OpenModelIDs = append(out.OpenModelIDs, p.ModelID)
						}
					}
				}
				return nil
			}
		}
		return ErrForbidden
	})
	if refused {
		return GatewayIdentity{}, ErrForbidden
	}
	return
}

func (s *Store) AuthorizeGateway(ctx context.Context, in GatewayAuthorizeInput) (out GatewayAuthorization, err error) {
	// Validate each operand before addition; the control plane never trusts caller prices or usage.
	if !gatewayTaskMetadata(aisecurity.Decision{SourceDigests: in.SourceDigests}) {
		return out, ErrInvalid
	}
	if !gatewayText(in.WorkspaceSlug, 128) || !gatewayHash.MatchString(in.TokenHash) || !gatewayRuntimeID.MatchString(in.ApplicationID) || !gatewayRuntimeID.MatchString(in.PrincipalID) || !gatewayText(in.RequestID, 200) || !gatewayHash.MatchString(in.RequestDigest) || !gatewayHash.MatchString(in.CatalogDigest) || !slices.Contains([]string{"model", "tool", "rag"}, in.Kind) || in.InputBytes < 0 || in.InputBytes > 16_777_216 || in.ProjectionBytes < 0 || in.ProjectionBytes > 1_048_576 || in.MediaBytes < 0 || in.MediaBytes > 8_388_608 || !gatewayCurrentMediaMetadata(in.MediaDigests, in.MediaInspectionVersion) || in.MaxOutputTokens < 0 || in.MaxOutputTokens > 1_000_000 || len(in.Target) > 2048 {
		return out, ErrInvalid
	}
	if in.Kind == "model" && (!gatewayRuntimeID.MatchString(in.ModelID) || in.MaxOutputTokens == 0) || in.Kind == "tool" && (!gatewayRuntimeID.MatchString(in.ToolID) || !gatewayRuntimeID.MatchString(in.Action)) {
		return out, ErrInvalid
	}
	if in.InputBytes > 1_048_576 && len(in.MediaDigests) == 0 && len(in.SourceDigests) == 0 || len(in.MediaDigests) == 0 && (in.MediaBytes != 0 || in.ProjectionBytes != 0) {
		return out, ErrInvalid
	}
	requestHash := gatewayDigest(in)
	var refused bool
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var ws, credID int64
		var appID string
		// A credential can only select its own workspace and application. Revoke waits for in-flight admission.
		e := tx.QueryRow(ctx, `SELECT c.workspace_id,c.id,c.application_id FROM plume.ai_gateway_credentials c JOIN plume.workspaces w ON w.id=c.workspace_id WHERE w.slug=$1 AND c.token_hash=$2 AND c.enabled AND (c.expires_at IS NULL OR c.expires_at>clock_timestamp()) FOR SHARE OF c`, in.WorkspaceSlug, in.TokenHash).Scan(&ws, &credID, &appID)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrForbidden
		}
		if e != nil {
			return e
		}
		if e = checkNodeAuthority(ctx, tx, ws, "gateway"); e != nil {
			return e
		}
		if refused, e = witnessDefenseHold(ctx, tx, ws, credID); e != nil || refused {
			return e
		}
		access, e := spearForCredential(ctx, tx, ws, credID)
		if e != nil {
			return e
		}
		if !access.permits(in) {
			refused = true
			return access.witness(ctx, tx, ws)
		}
		toolFact := gatewaygovernance.TaskCheckInput{TargetRef: in.TargetRef, TaskContext: in.TaskContext, ApprovalID: in.ApprovalID, RequestID: in.RequestID, RequestDigest: in.RequestDigest, Kind: in.Kind, CatalogDigest: in.CatalogDigest, ApplicationID: in.ApplicationID, PrincipalID: in.PrincipalID, ModelID: in.ModelID, ToolID: in.ToolID, Action: in.Action, Target: in.Target}
		toolPolicy, e := gatewayCurrentCatalogPolicy(ctx, tx, ws, toolFact, true)
		if e != nil {
			return e
		}
		if in.TargetRef != 0 {
			toolFact.Target = toolPolicy.target
			in.Target = toolPolicy.target
			in.TargetRef = 0
		}
		c, e := gatewayConfig(ctx, tx, ws, " FOR SHARE")
		if e != nil {
			return e
		}
		repair, e := defenseRepairRevision(ctx, tx, ws, credID, c.Revision)
		if e != nil {
			return e
		}
		if access.level == 1 {
			repair = access.id
		}
		if repair != in.RepairRevision {
			return ErrForbidden
		}
		if !c.Enabled || c.CatalogDigest != in.CatalogDigest {
			return ErrForbidden
		}
		var app *GatewayApplication
		for i := range c.Applications {
			if c.Applications[i].ID == appID {
				app = &c.Applications[i]
				break
			}
		}
		if app == nil || !app.Enabled || app.ID != in.ApplicationID || app.PrincipalID != in.PrincipalID {
			return ErrForbidden
		}
		if in.Kind == "model" && !slices.Contains(app.ModelIDs, in.ModelID) || in.Kind == "tool" && !slices.Contains(app.ToolIDs, in.ToolID) || in.Kind == "rag" && !app.AllowRag {
			return ErrForbidden
		}
		var provider GatewayProvider
		if in.Kind == "model" {
			found := false
			for _, p := range c.Providers {
				if p.ModelID == in.ModelID && p.Enabled {
					provider = p
					found = true
					break
				}
			}
			if !found {
				return ErrForbidden
			}
		}
		var reserved, spent int64
		if e = tx.QueryRow(ctx, `SELECT reserved_micros,spent_micros FROM plume.ai_gateway_accounts WHERE workspace_id=$1 AND application_id=$2 FOR UPDATE`, ws, appID).Scan(&reserved, &spent); e != nil {
			return e
		}
		if e = gatewayCurrentToolApproval(ctx, tx, ws, toolPolicy, toolFact, in.LeaseChainDigest, in.LeaseProtocolVersion); e != nil {
			return e
		}

		// Even an idempotent reservation replay must present the current execution
		// epoch. Older nodes and loaded old approved catalog snapshots cannot admit.
		if in.TaskID != "" {
			fact := gatewaygovernance.TaskCheckInput{TaskContext: in.TaskContext, WorkspaceSlug: in.WorkspaceSlug, TokenHash: in.TokenHash, ApplicationID: in.ApplicationID, PrincipalID: in.PrincipalID, CatalogDigest: in.CatalogDigest, Kind: in.Kind, ModelID: in.ModelID, ToolID: in.ToolID, Action: in.Action, Target: in.Target}
			actual, chain, _, e := gatewayCheckTask(ctx, tx, fact)
			if e != nil {
				return e
			}
			if actual != ws {
				return ErrForbidden
			}
			if e = gatewayTaskLeasePin(in.TaskContext, chain, true); e != nil {
				return e
			}
		}
		var priorHash string
		var prior []byte
		e = tx.QueryRow(ctx, `SELECT request_hash,authorized FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND request_id=$2`, ws, in.RequestID).Scan(&priorHash, &prior)
		if e == nil {
			if e = tenantAccepting(ctx, tx, ws); e != nil {
				return e
			}
			if priorHash != requestHash {
				return ErrConflict
			}
			if e = json.Unmarshal(prior, &out); e != nil {
				return e
			}
			out.Replayed = true
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if access.level == 1 {
			if provider.ResponseFormat != "openai_chat" {
				return ErrForbidden
			}
			if e = access.capacity(ctx, tx, ws); e != nil {
				return e
			}
			if e = access.witness(ctx, tx, ws); e != nil {
				return e
			}
		}
		if e = gatewayAuthorizeAttempt(ctx, tx, ws, in, c, provider); e != nil {
			return e
		}
		if e = gatewayClaimRequest(ctx, tx, ws, in, "provider"); e != nil {
			return e
		}
		// One input byte counts as one token and the full configured output bound is reserved.
		tokens := max(int64(1), in.InputBytes+in.ProjectionBytes+in.MaxOutputTokens)
		var cost, inputPrice, outputPrice int64
		if in.Kind == "model" && (app.enforcesCostQuota() || in.TaskID != "") {
			// Explicit task budgets retain a quote even when the application only enforces rate limits.
			inputPrice, outputPrice = provider.InputMicrosPerMillion, provider.OutputMicrosPerMillion
			cost = gatewayCost(in.InputBytes+in.ProjectionBytes, inputPrice) + gatewayCost(in.MaxOutputTokens, outputPrice)
		}
		if in.Kind == "model" && app.enforcesCostQuota() && (app.BudgetMicros == 0 || spent+reserved > app.BudgetMicros-cost) {
			return ErrGatewayBudget
		}
		if app.RequestsPerMinute == 0 || app.TokensPerMinute == 0 {
			return ErrGatewayRate
		}
		if e = gatewayTaskReserve(ctx, tx, ws, in, cost); e != nil {
			return e
		}
		window, e := chargeGatewayWindow(ctx, tx, ws, *app, tokens)
		if e != nil {
			return e
		}
		id, e := gatewayRandomID()
		if e != nil {
			return e
		}
		out = GatewayAuthorization{ProjectionBytes: in.ProjectionBytes, MediaBytes: in.MediaBytes, MediaDigests: in.MediaDigests, MediaInspectionVersion: in.MediaInspectionVersion, ParentRequestID: in.ParentRequestID, RootModelID: in.RootModelID, PreviousReservationID: in.PreviousReservationID, Attempt: in.Attempt, FallbackModelIDs: append([]string{}, provider.FallbackModelIDs...), ConfigRevision: c.Revision, RequestID: in.RequestID, RequestDigest: in.RequestDigest, CatalogDigest: in.CatalogDigest, Kind: in.Kind, CredentialID: credID, ReservationID: id, ApplicationID: appID, PrincipalID: app.PrincipalID, ModelID: in.ModelID, ProviderID: provider.ID, Provider: provider.Provider, UpstreamModel: provider.UpstreamModel, EndpointRef: provider.EndpointRef, SecretRef: provider.SecretRef, Region: provider.Region, ResponseFormat: provider.ResponseFormat, MaxCostMicros: cost, MaxTokens: tokens}
		out.ApprovalID = in.ApprovalID
		out.TaskContext = in.TaskContext
		out.SourceDigests = append([]string{}, in.SourceDigests...)
		var taskSources []gatewaygovernance.TaskSource
		if in.ResultsOnly && in.TaskID != "" && len(in.SourceDigests) > 0 {
			taskSources, e = gatewayResultTaskSources(ctx, tx, ws, toolFact, in.SourceDigests)
			if e != nil {
				return e
			}
		}
		raw, e := json.Marshal(gatewayReservationEvidence{GatewayAuthorization: out, RepairRevision: repair, RequiredMediaInspectionVersion: aisecurity.MediaInspectionVersion, TaskSources: taskSources})
		if e != nil {
			return e
		}
		if e = useTenantQuota(ctx, tx, ws, "gateway", 1); e != nil {
			return e
		}
		var writes pgx.Batch
		writes.Queue(`INSERT INTO plume.ai_gateway_reservations(id,workspace_id,application_id,credential_id,request_id,request_hash,model_id,reserved_micros,reserved_tokens,input_price,output_price,authorized,window_start,parent_request_id,root_model_id,attempt,previous_reservation_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, id, ws, appID, credID, in.RequestID, requestHash, in.ModelID, cost, tokens, inputPrice, outputPrice, raw, window, in.ParentRequestID, in.RootModelID, in.Attempt, in.PreviousReservationID).Exec(oneGatewayRow)
		if cost != 0 {
			writes.Queue(`UPDATE plume.ai_gateway_accounts SET reserved_micros=reserved_micros+$3 WHERE workspace_id=$1 AND application_id=$2`, ws, appID, cost).Exec(oneGatewayRow)
		}
		return storeError(identityAuditAfter(ctx, tx, &writes, ws, 0, "gateway.call_reserved", id, gatewayCallSummary{Version: 1, Kind: in.Kind, CredentialID: credID, Revision: c.Revision, ReservedTokens: tokens, ReservedMicros: cost, Attempt: in.Attempt}))
	})
	if refused {
		return GatewayAuthorization{}, ErrForbidden
	}
	return
}

func settleGatewayTx(ctx context.Context, tx pgx.Tx, in GatewaySettlement) error {
	if !gatewayText(in.WorkspaceSlug, 128) || len(in.ReservationID) != 32 || !gatewayHash.MatchString(in.RequestDigest) || in.Audit == nil {
		return ErrInvalid
	}
	audit := in.Audit
	if !validGatewayRuntimeEvidence(*audit) {
		return ErrInvalid
	}
	raw, e := json.Marshal(audit)
	if e != nil || len(raw) > 65536 || !gatewayText(audit.EventID, 200) || audit.ObservedAt.IsZero() || audit.ObservedAt.After(time.Now().Add(5*time.Minute)) || !gatewayText(audit.AttemptID, 200) || audit.RequestID == "" || audit.Decision.RequestDigest != in.RequestDigest {
		return ErrInvalid
	}
	if audit.Stage != "completed" && !(audit.Stage == "decision" && audit.Decision.Outcome != "allow") {
		return ErrInvalid
	}
	if !slices.Contains([]string{"allow", "deny"}, audit.Decision.Outcome) || !audit.Execution.Attempted && audit.Execution.Outcome != "not_attempted" || audit.Execution.Attempted && audit.Execution.Outcome == "not_attempted" || audit.Stage == "decision" && audit.Execution.Attempted || audit.Execution.Outcome == "succeeded" && audit.Decision.Outcome != "allow" || audit.Execution.HTTPStatus < 0 || audit.Execution.HTTPStatus > 599 {
		return ErrInvalid
	}
	if !slices.Contains([]string{"succeeded", "not_attempted", "unknown", "failed", "blocked_output"}, audit.Execution.Outcome) {
		return ErrInvalid
	}
	digest := gatewayDigest(in)
	var ws int64
	var appID string
	if e := tx.QueryRow(ctx, `SELECT r.workspace_id,r.application_id FROM plume.ai_gateway_reservations r JOIN plume.workspaces w ON w.id=r.workspace_id WHERE w.slug=$1 AND r.id=$2`, in.WorkspaceSlug, in.ReservationID).Scan(&ws, &appID); e != nil {
		return storeError(e)
	}
	// Always account -> reservation -> audit; the same order as admission prevents cross-node deadlocks.
	var dummy int64
	if e := tx.QueryRow(ctx, `SELECT reserved_micros FROM plume.ai_gateway_accounts WHERE workspace_id=$1 AND application_id=$2 FOR UPDATE`, ws, appID).Scan(&dummy); e != nil {
		return e
	}
	var reserved, tokens int64
	var state, prior string
	var window time.Time
	var authorized []byte
	var saved gatewayReservationEvidence
	var priorUsage *aisecurity.GatewayProviderUsage
	if e := tx.QueryRow(ctx, `SELECT reserved_micros,reserved_tokens,state,settlement_hash,window_start,authorized,provider_usage FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, ws, in.ReservationID).Scan(&reserved, &tokens, &state, &prior, &window, &authorized, &priorUsage); e != nil {
		return e
	}
	if e := json.Unmarshal(authorized, &saved); e != nil {
		return e
	}
	admission := saved.GatewayAuthorization
	if !gatewayReservationMediaCompatible(saved, audit.Decision) {
		return ErrForbidden
	}
	if admission.RequestDigest != in.RequestDigest || admission.RequestID != audit.RequestID || admission.CatalogDigest != audit.Decision.CatalogDigest || admission.ApplicationID != audit.Decision.ApplicationID || admission.PrincipalID != audit.Decision.PrincipalID || admission.Kind != audit.Decision.Kind {
		return ErrForbidden
	}
	if usage := audit.ProviderUsage; usage != nil {
		if admission.ResponseFormat != "openai_chat" || admission.ProviderID == "" {
			return ErrForbidden
		}
		if priorUsage != nil && *priorUsage != *usage {
			return ErrConflict
		}
	}
	if admission.TaskID != audit.Decision.TaskID || admission.LeaseChainDigest != audit.Decision.LeaseChainDigest || admission.LeaseProtocolVersion != audit.Decision.LeaseProtocolVersion {
		return ErrForbidden
	}
	if (admission.TaskID != "" || len(admission.SourceDigests) > 0) && (audit.RuntimeProtocolVersion != aisecurity.RuntimeProtocolVersion || audit.InspectionVersion != aisecurity.InspectionVersion) {
		return ErrForbidden
	}
	for _, pin := range admission.SourceDigests {
		if !slices.Contains(audit.Decision.SourceDigests, pin) {
			return ErrForbidden
		}
	}
	if admission.TaskID != "" {
		task, e := gatewayTask(ctx, tx, ws, admission.TaskID)
		if e != nil {
			return e
		}
		if audit.Decision.TaskPurpose != task.Purpose || audit.Decision.TaskScopeDigest != task.ScopeDigest {
			return ErrForbidden
		}
	}
	if len(admission.MediaDigests) > 0 {
		if audit.Decision.MediaInspectionVersion != admission.MediaInspectionVersion {
			return ErrForbidden
		}
		for _, d := range admission.MediaDigests {
			if !slices.Contains(audit.Decision.MediaDigests, d) {
				return ErrForbidden
			}
		}
	}
	if state == "settled" {
		if prior == digest {
			return nil
		}
		return ErrConflict
	}
	var previous string
	e = tx.QueryRow(ctx, `SELECT event_hash FROM plume.ai_gateway_runtime_events WHERE workspace_id=$1 AND event_id=$2`, ws, audit.EventID).Scan(&previous)
	if e == nil {
		if previous == digest {
			return nil
		}
		return ErrConflict
	}
	if !errors.Is(e, pgx.ErrNoRows) {
		return e
	}
	if state == "unknown" && !audit.Execution.Attempted {
		return ErrConflict
	}
	// Keep the account, reservation and audit lock order. Batch the writes
	// only after verifying the prior event, contract pins and terminal facts.
	var writes pgx.Batch
	writes.Queue(`INSERT INTO plume.ai_gateway_runtime_events(workspace_id,event_id,reservation_id,event_hash)
		VALUES($1,$2,$3,$4)`, ws, audit.EventID, in.ReservationID, digest).Exec(oneGatewayRow)
	if admission.Kind == "model" && audit.Execution.Attempted && (audit.Execution.Outcome == "succeeded" || audit.Execution.Outcome == "failed" && slices.Contains([]int{429, 502, 503, 504}, audit.Execution.HTTPStatus)) {
		failed := audit.Execution.Outcome != "succeeded"
		writes.Queue(`INSERT INTO plume.ai_gateway_route_health(workspace_id,provider_id,failures,open_until,last_outcome) VALUES($1,$2,$3,NULL,$4) ON CONFLICT(workspace_id,provider_id) DO UPDATE SET failures=CASE WHEN $3=0 THEN 0 ELSE ai_gateway_route_health.failures+1 END,open_until=CASE WHEN $3=0 THEN NULL WHEN ai_gateway_route_health.failures+1>=3 THEN clock_timestamp()+interval '30 seconds' ELSE ai_gateway_route_health.open_until END,last_outcome=$4`, ws, admission.ProviderID, map[bool]int{true: 1, false: 0}[failed], audit.Execution.Outcome).Exec(oneGatewayRow)
	}
	if audit.Execution.Attempted && audit.Execution.Outcome != "succeeded" {
		writes.Queue(`UPDATE plume.ai_gateway_reservations SET state='unknown',last_audit=$3,provider_usage=COALESCE(provider_usage,$4::jsonb)
			WHERE workspace_id=$1 AND id=$2`, ws, in.ReservationID, raw, audit.ProviderUsage).Exec(oneGatewayRow)
		return storeError(recordGatewayTerminalAudit(ctx, tx, &writes, ws, "gateway.call_unknown", in.ReservationID, *audit, 0, 0))
	}
	// Success consumes the full quote already counted in the minute window.
	// Only a proven pre-dispatch rejection can return those tokens.
	cost, chargedTokens := int64(0), int64(0)
	if audit.Execution.Attempted {
		cost = reserved
		chargedTokens = tokens
	}
	if reserved != 0 {
		writes.Queue(`UPDATE plume.ai_gateway_accounts SET reserved_micros=reserved_micros-$3,spent_micros=spent_micros+$4
			WHERE workspace_id=$1 AND application_id=$2`, ws, appID, reserved, cost).Exec(oneGatewayRow)
	}
	if admission.TaskID != "" {
		// Task settlement reads and locks the ancestor chain. Flush in the
		// original order before acquiring those locks, still in this tx.
		if err := tx.SendBatch(ctx, &writes).Close(); err != nil {
			return storeError(err)
		}
		writes = pgx.Batch{}
		if err := gatewayTaskSettle(ctx, tx, ws, admission, reserved, cost); err != nil {
			return err
		}
	}
	if chargedTokens != tokens {
		// Expired windows may already be pruned. Never touch a newer minute.
		writes.Queue(`UPDATE plume.ai_gateway_windows SET tokens=tokens-$4 WHERE workspace_id=$1 AND application_id=$2 AND window_start=$3`, ws, appID, window, tokens)
	}
	writes.Queue(`UPDATE plume.ai_gateway_reservations
		SET state='settled',actual_micros=$3,actual_tokens=$4,settlement_hash=$5,settled_at=clock_timestamp(),
		    last_audit=$6,provider_usage=COALESCE(provider_usage,$7::jsonb)
		WHERE workspace_id=$1 AND id=$2`, ws, in.ReservationID, cost, chargedTokens, digest, raw, audit.ProviderUsage).Exec(oneGatewayRow)
	return storeError(recordGatewayTerminalAudit(ctx, tx, &writes, ws, "gateway.call_settled", in.ReservationID, *audit, cost, chargedTokens))
}

func (s *Store) GatewayHeartbeat(ctx context.Context, slug string, node GatewayNode) error {
	if node.Capabilities == nil {
		node.Capabilities = []string{}
	}
	if len(node.Capabilities) > 16 || node.Version != "" && !gatewayRuntimeID.MatchString(node.Version) {
		return ErrInvalid
	}
	for _, cap := range node.Capabilities {
		if !slices.Contains([]string{"streaming_strict_hold", "multimodal_projection", "encrypted_exact_cache", "governed_fallback", "task_scope_and_kill", "source_document_binding"}, cap) {
			return ErrInvalid
		}
	}
	if !gatewayText(slug, 128) || !gatewayID.MatchString(node.ID) || !slices.Contains([]string{"healthy", "degraded", "open"}, node.Status) || node.Failures < 0 || node.Failures > 1_000_000 {
		return ErrInvalid
	}
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var ws int64
		var changed, recovered bool
		if a, ok := ctx.Value(nodeAuthorityKey{}).(nodeAuthority); ok {
			if a.id != 0 && a.ref != node.ID {
				return ErrForbidden
			}
			if e := checkNodeAuthority(ctx, tx, a.ws, "gateway"); e != nil {
				return e
			}
		}
		// PostgreSQL 18 returns the row actually replaced by this upsert,
		// including when two first heartbeats overlap for the same node.
		e := tx.QueryRow(ctx, `
			INSERT INTO plume.ai_gateway_nodes(workspace_id,id,status,failures,capabilities,version)
			SELECT w.id,$2,$3,$4,$5,$6 FROM plume.workspaces w WHERE w.slug=$1
			ON CONFLICT(workspace_id,id) DO UPDATE SET status=EXCLUDED.status,failures=EXCLUDED.failures,
				capabilities=EXCLUDED.capabilities,version=EXCLUDED.version,last_seen_at=clock_timestamp()
			RETURNING NEW.workspace_id, OLD.status IS DISTINCT FROM NEW.status OR OLD.version IS DISTINCT FROM NEW.version
				OR NOT (OLD.capabilities @> NEW.capabilities AND OLD.capabilities <@ NEW.capabilities),
				coalesce(NEW.status='healthy' AND OLD.last_seen_at<=NEW.last_seen_at-interval '90 seconds',false)`,
			slug, node.ID, node.Status, node.Failures, node.Capabilities, node.Version).Scan(&ws, &changed, &recovered)
		if e != nil {
			return storeError(e)
		}
		if a, ok := ctx.Value(nodeAuthorityKey{}).(nodeAuthority); ok && a.ws != ws {
			return ErrForbidden
		}
		if changed || recovered {
			if err := queueControlCheck(ctx, tx, ws); err != nil {
				return err
			}
		}
		if changed {
			return identityAudit(ctx, tx, ws, 0, "gateway.node_state", node.ID, map[string]any{"status": node.Status, "failures": node.Failures, "capabilities": node.Capabilities, "version": node.Version, "evidenceBasis": "node_reported_capabilities"})
		}
		return nil
	})
}

func (s *Store) GatewayReservations(ctx context.Context, ws, actor int64, after string, limit int) (out []map[string]any, err error) {
	if limit < 1 || limit > 200 || after != "" && !gatewayReserveID.MatchString(after) {
		return nil, ErrInvalid
	}
	out = []map[string]any{}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		key, e := loadFlowResultKey(ctx, tx, ws)
		if e != nil {
			return e
		}
		config, e := gatewayConfig(ctx, tx, ws, "")
		if e != nil {
			return e
		}
		catalog := newGatewayHistoryCatalog(config)
		rows, e := tx.Query(ctx, `SELECT id,application_id,model_id,reserved_micros,reserved_tokens,state,actual_micros,actual_tokens,created_at,settled_at FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND id>$2
			AND ($2='' OR EXISTS(SELECT 1 FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND id=$2))
			ORDER BY id LIMIT $3`, ws, after, limit)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var id, app, model, state string
			var cost, tokens int64
			var chargedCost, chargedTokens *int64
			var created time.Time
			var settled *time.Time
			if e = rows.Scan(&id, &app, &model, &cost, &tokens, &state, &chargedCost, &chargedTokens, &created, &settled); e != nil {
				return e
			}
			app = gatewayHistoryAlias(key, "application", app, catalog.apps)
			model = gatewayHistoryAlias(key, "model", model, catalog.models)
			out = append(out, map[string]any{"id": id, "applicationId": app, "requestId": "call-" + id, "modelId": model, "reservedMicros": cost, "reservedTokens": tokens, "state": state, "chargedQuoteMicros": chargedCost, "chargedBoundTokens": chargedTokens, "createdAt": created, "settledAt": settled})
		}
		return rows.Err()
	})
	return
}
