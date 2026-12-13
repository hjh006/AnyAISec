package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const gatewayFinOpsPageSize = 50

var (
	gatewayInvoiceRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/@-]{0,119}$`)
	gatewayCurrency   = regexp.MustCompile(`^[A-Z]{3}$`)
	gatewayReserveID  = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

type GatewayInvoiceInput struct {
	StatementRef       string `json:"statementRef"`
	LineRef            string `json:"lineRef"`
	Currency           string `json:"currency"`
	AmountMicros       *int64 `json:"amountMicros"`
	DocumentSHA256     string `json:"documentSha256,omitempty"`
	ProviderResponseID string `json:"providerResponseId,omitempty"`
}

type GatewayInvoiceLine struct {
	StatementRef   string    `json:"statementRef"`
	LineRef        string    `json:"lineRef"`
	Currency       string    `json:"currency"`
	AmountMicros   int64     `json:"amountMicros"`
	DocumentSHA256 string    `json:"documentSha256,omitempty"`
	MatchBasis     string    `json:"matchBasis"`
	RecordedBy     int64     `json:"recordedBy"`
	RecordedAt     time.Time `json:"recordedAt"`
}

type GatewayFinOpsCall struct {
	ReservationID            string                           `json:"reservationId"`
	RequestID                string                           `json:"requestId"`
	ParentRequestID          string                           `json:"parentRequestId,omitempty"`
	Attempt                  int                              `json:"attempt"`
	ApplicationID            string                           `json:"applicationId"`
	ModelID                  string                           `json:"modelId"`
	Provider                 string                           `json:"provider"`
	ProviderID               string                           `json:"providerId"`
	State                    string                           `json:"state"`
	CreatedAt                time.Time                        `json:"createdAt"`
	ReservedMicros           int64                            `json:"reservedMicros"`
	ChargedQuoteMicros       *int64                           `json:"chargedQuoteMicros"`
	Attempted                *bool                            `json:"attempted"`
	ProviderUsage            *aisecurity.GatewayProviderUsage `json:"providerUsage"`
	UsagePriceEstimateMicros *int64                           `json:"usagePriceEstimateMicros"`
	Invoice                  *GatewayInvoiceLine              `json:"invoice"`
	Reconciliation           string                           `json:"reconciliation"`
	InvoiceDeltaMicros       *int64                           `json:"invoiceDeltaMicros"`
}

type GatewayFinOpsPage struct {
	Items      []GatewayFinOpsCall `json:"items"`
	NextCursor string              `json:"nextCursor,omitempty"`
}

// GatewayUsageHistory returns the call facts used by the ordinary usage page.
func (s *Store) GatewayUsageHistory(ctx context.Context, ws, actor int64, requestID, before string) (GatewayFinOpsPage, error) {
	return s.gatewayCallHistory(ctx, ws, actor, requestID, before, false)
}

func (s *Store) GatewayFinOps(ctx context.Context, ws, actor int64, requestID, before string) (GatewayFinOpsPage, error) {
	return s.gatewayCallHistory(ctx, ws, actor, requestID, before, true)
}

func gatewayResultRequestID(id string) bool {
	return gatewayReserveID.MatchString(id) || gatewayHash.MatchString(id)
}

func ValidGatewayUsageRequestRef(id string) bool {
	return id == "" || gatewayResultRequestID(id) || strings.HasPrefix(id, "call-") && gatewayReserveID.MatchString(id[5:]) ||
		strings.HasPrefix(id, "group-") && gatewayReserveID.MatchString(id[6:])
}

type gatewayHistoryCatalog struct{ apps, models, providers, channels map[string]bool }

func newGatewayHistoryCatalog(c GatewayConfig) gatewayHistoryCatalog {
	v := gatewayHistoryCatalog{map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}}
	for _, app := range c.Applications {
		v.apps[app.ID] = true
	}
	for _, p := range c.Providers {
		v.models[p.ModelID] = true
		v.providers[p.Provider] = true
		v.channels[p.ID] = true
	}
	return v
}

func gatewayHistoryAlias(key flowResultKey, kind, value string, registered map[string]bool) string {
	if value == "" || registered[value] {
		return value
	}
	ref := key.ref("gateway-usage-"+kind, value)
	if kind == "application" {
		return "application-r." + strings.TrimPrefix(ref, "~")
	}
	return kind + "-" + ref
}

func gatewayHistoryUsage(raw []byte) *aisecurity.GatewayProviderUsage {
	var v struct {
		Source                                 string
		InputTokens, OutputTokens, TotalTokens *int64
	}
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil || v.InputTokens == nil || v.OutputTokens == nil || v.TotalTokens == nil ||
		v.Source != aisecurity.GatewayUsageDirect && v.Source != aisecurity.GatewayUsageFixedBifrost ||
		*v.InputTokens < 0 || *v.OutputTokens < 0 || *v.InputTokens > 1_000_000_000 || *v.OutputTokens > 1_000_000_000 ||
		*v.TotalTokens > 1_000_000_000 || *v.TotalTokens != *v.InputTokens+*v.OutputTokens {
		return nil
	}
	return &aisecurity.GatewayProviderUsage{Source: v.Source, InputTokens: *v.InputTokens, OutputTokens: *v.OutputTokens, TotalTokens: *v.TotalTokens}
}

func (s *Store) gatewayCallHistory(ctx context.Context, ws, actor int64, requestID, before string, financial bool) (out GatewayFinOpsPage, err error) {
	if requestID != "" && !gatewayText(requestID, 128) || before != "" && !gatewayReserveID.MatchString(before) {
		return out, ErrInvalid
	}
	out.Items = []GatewayFinOpsCall{}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, ws, actor, false)
		if err != nil {
			return err
		}
		if role != "owner" {
			return ErrForbidden
		}
		key, err := loadFlowResultKey(ctx, tx, ws)
		if err != nil {
			return err
		}
		cfg, err := gatewayConfig(ctx, tx, ws, "")
		if err != nil {
			return err
		}
		catalog := newGatewayHistoryCatalog(cfg)
		cols := `r.id,(r.parent_request_id<>'' AND r.request_id=r.parent_request_id),r.attempt,r.application_id,r.model_id,
			COALESCE(r.authorized->>'provider',''), COALESCE(r.authorized->>'providerId',''), r.state,r.created_at,
			CASE r.last_audit#>>'{execution,attempted}' WHEN 'true' THEN TRUE WHEN 'false' THEN FALSE END,
			CASE WHEN jsonb_typeof(r.provider_usage)='object' THEN jsonb_build_object(
				'source',r.provider_usage->'source','inputTokens',r.provider_usage->'inputTokens',
				'outputTokens',r.provider_usage->'outputTokens','totalTokens',r.provider_usage->'totalTokens') END,
			CASE WHEN r.parent_request_id<>'' THEN (SELECT first.id FROM plume.ai_gateway_reservations first
				WHERE first.workspace_id=r.workspace_id AND first.parent_request_id=r.parent_request_id AND first.parent_request_id<>'' AND first.authorized->>'kind'='model'
				ORDER BY first.attempt LIMIT 1) END`
		from := ` FROM plume.ai_gateway_reservations r`
		if financial {
			cols += `,r.reserved_micros,r.actual_micros,r.input_price,r.output_price,
				CASE WHEN i.request_id IS NOT NULL THEN jsonb_build_object('statementRef',i.statement_ref,
					'currency',i.currency,'amountMicros',i.amount_micros,'matchBasis',i.match_basis,'recordedBy',i.recorded_by,'recordedAt',i.recorded_at) END`
			from += ` LEFT JOIN plume.ai_gateway_invoice_lines i USING(workspace_id,request_id)`
		}
		// Resolve references inside PostgreSQL so historical join keys do not
		// leave the database, including when a group straddles two pages.
		filter := requestID
		match := " AND ($2='' OR r.request_id=$2 OR r.parent_request_id=$2)"
		if ref, ok := strings.CutPrefix(requestID, "call-"); ok && gatewayReserveID.MatchString(ref) {
			filter, match = ref, " AND r.id=$2"
		} else if ref, ok := strings.CutPrefix(requestID, "group-"); ok && gatewayReserveID.MatchString(ref) {
			filter, match = ref, ""
			from += ` JOIN (SELECT NULLIF(parent_request_id,'') AS group_key FROM plume.ai_gateway_reservations
				WHERE workspace_id=$1 AND id=$2 AND authorized->>'kind'='model') g
				ON (r.parent_request_id=g.group_key OR r.request_id=g.group_key)`
		}
		rows, err := tx.Query(ctx, "SELECT "+cols+from+`
			WHERE r.workspace_id=$1 AND r.authorized->>'kind'='model'`+match+`
			AND ($3='' OR (r.created_at,r.id)<(SELECT created_at,id FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND id=$3))
			ORDER BY r.created_at DESC,r.id DESC LIMIT $4`, ws, filter, before, gatewayFinOpsPageSize+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var call GatewayFinOpsCall
			var usage []byte
			var anchor *string
			var rootAttempt bool
			var inputPrice, outputPrice int64
			fields := []any{&call.ReservationID, &rootAttempt, &call.Attempt, &call.ApplicationID, &call.ModelID, &call.Provider, &call.ProviderID, &call.State, &call.CreatedAt, &call.Attempted, &usage, &anchor}
			if financial {
				fields = append(fields, &call.ReservedMicros, &call.ChargedQuoteMicros, &inputPrice, &outputPrice, &call.Invoice)
			}
			if err := rows.Scan(fields...); err != nil {
				return err
			}
			call.RequestID = "call-" + call.ReservationID
			if anchor != nil {
				call.ParentRequestID = "group-" + *anchor
				if rootAttempt {
					call.RequestID = call.ParentRequestID
				}
			}
			call.ApplicationID = gatewayHistoryAlias(key, "application", call.ApplicationID, catalog.apps)
			call.ModelID = gatewayHistoryAlias(key, "model", call.ModelID, catalog.models)
			call.Provider = gatewayHistoryAlias(key, "provider", call.Provider, catalog.providers)
			call.ProviderID = gatewayHistoryAlias(key, "channel", call.ProviderID, catalog.channels)
			call.ProviderUsage = gatewayHistoryUsage(usage)
			if financial {
				if call.Invoice != nil {
					call.Invoice.StatementRef = "statement-" + key.ref("gateway-invoice-statement", call.Invoice.StatementRef)
					call.Invoice.LineRef = "line-" + call.ReservationID
				}
				call.setReconciliation(inputPrice, outputPrice)
			}
			out.Items = append(out.Items, call)
		}
		if len(out.Items) > gatewayFinOpsPageSize {
			out.Items = out.Items[:gatewayFinOpsPageSize]
			out.NextCursor = out.Items[gatewayFinOpsPageSize-1].ReservationID
		}
		return rows.Err()
	})
	return out, err
}

func (call *GatewayFinOpsCall) setReconciliation(inputPrice, outputPrice int64) {
	if usage := call.ProviderUsage; usage != nil {
		estimate := gatewayCost(usage.InputTokens, inputPrice) + gatewayCost(usage.OutputTokens, outputPrice)
		call.UsagePriceEstimateMicros = &estimate
	}
	call.Reconciliation = "invoice_missing"
	if call.Invoice == nil {
		return
	}
	switch {
	case call.Invoice.Currency != "USD":
		call.Reconciliation = "currency_not_comparable"
	case call.UsagePriceEstimateMicros == nil:
		call.Reconciliation = "usage_missing"
	default:
		delta := call.Invoice.AmountMicros - *call.UsagePriceEstimateMicros
		call.InvoiceDeltaMicros = &delta
		call.Reconciliation = "amount_difference"
		if delta == 0 {
			call.Reconciliation = "amount_match"
		}
	}
}

// RecordGatewayInvoice attaches an owner-reviewed invoice line to an attempted
// model call. It cannot change quota, the admission record, or settlement state.
func (s *Store) RecordGatewayInvoice(ctx context.Context, ws, actor int64, reservationID string, in GatewayInvoiceInput) error {
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	if !gatewayReserveID.MatchString(reservationID) || !gatewayInvoiceRef.MatchString(in.StatementRef) ||
		!gatewayInvoiceRef.MatchString(in.LineRef) || !gatewayCurrency.MatchString(in.Currency) || in.AmountMicros == nil ||
		*in.AmountMicros < -1_000_000_000_000_000 || *in.AmountMicros > 1_000_000_000_000_000 ||
		in.DocumentSHA256 != "" && !gatewayHash.MatchString(in.DocumentSHA256) ||
		in.ProviderResponseID != "" && !gatewayText(in.ProviderResponseID, 255) {
		return ErrInvalid
	}
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, ws, actor, true)
		if err != nil {
			return err
		}
		if role != "owner" {
			return ErrForbidden
		}
		var requestID string
		var attempted *bool
		var savedJSON []byte
		var usage *aisecurity.GatewayProviderUsage
		err = tx.QueryRow(ctx, `SELECT request_id,(last_audit->'execution'->>'attempted')::boolean,authorized,provider_usage
			FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, ws, reservationID).
			Scan(&requestID, &attempted, &savedJSON, &usage)
		if err != nil {
			return storeError(err)
		}
		var admitted gatewayReservationEvidence
		if err := json.Unmarshal(savedJSON, &admitted); err != nil {
			return err
		}
		if admitted.Kind != "model" || admitted.Provider == "" || attempted == nil || !*attempted {
			return ErrConflict
		}
		line := GatewayInvoiceLine{
			StatementRef: in.StatementRef, LineRef: in.LineRef, Currency: in.Currency,
			AmountMicros: *in.AmountMicros, DocumentSHA256: in.DocumentSHA256, MatchBasis: "owner_mapping",
		}
		if in.ProviderResponseID != "" {
			if usage == nil || usage.ResponseIDHash != aisecurity.GatewayProviderResponseIDHash(in.ProviderResponseID) {
				return ErrConflict
			}
			line.MatchBasis = "provider_response_id"
		}
		var prior GatewayInvoiceLine
		err = tx.QueryRow(ctx, `SELECT statement_ref,line_ref,currency,amount_micros,document_sha256,match_basis
			FROM plume.ai_gateway_invoice_lines WHERE workspace_id=$1 AND request_id=$2`, ws, requestID).
			Scan(&prior.StatementRef, &prior.LineRef, &prior.Currency, &prior.AmountMicros, &prior.DocumentSHA256, &prior.MatchBasis)
		if err == nil {
			if prior == line {
				return nil
			}
			return ErrConflict
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		err = tx.QueryRow(ctx, `INSERT INTO plume.ai_gateway_invoice_lines
			(workspace_id,request_id,provider,statement_ref,line_ref,currency,amount_micros,document_sha256,match_basis,recorded_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			RETURNING recorded_at`, ws, requestID, admitted.Provider, line.StatementRef, line.LineRef,
			line.Currency, line.AmountMicros, line.DocumentSHA256, line.MatchBasis, actor).Scan(&line.RecordedAt)
		if err != nil {
			return storeError(err)
		}
		line.RecordedBy = actor
		return identityAudit(ctx, tx, ws, actor, "gateway.invoice_recorded", reservationID, json.RawMessage(gatewayInvoiceAuditSummary))
	})
}
