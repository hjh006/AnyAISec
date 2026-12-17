package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/jackc/pgx/v5"
)

const (
	endpointAIReportMaxAge = 7 * 24 * time.Hour
	endpointAIRetention    = 30 * 24 * time.Hour
	endpointAIFreshAge     = 24 * time.Hour
	endpointAIDeviceLimit  = 500
	endpointAIListLimit    = 100
)

type EndpointAIReceipt struct {
	ReceivedAt time.Time `json:"receivedAt"`
	Replayed   bool      `json:"replayed"`
}

type EndpointAITool struct {
	aiendpointdiscovery.ChinaLabel
	ID         string            `json:"id"`
	Name       string            `json:"name,omitempty"`
	Category   string            `json:"category"`
	Management string            `json:"management"`
	Review     *EndpointAIReview `json:"review,omitempty"`
}

type EndpointAIAgent struct {
	aiendpointdiscovery.Agent
	aiendpointdiscovery.ChinaLabel
	Name     string `json:"name"`
	Category string `json:"category"`
}

type EndpointAIModel struct {
	aiendpointdiscovery.Model
	aiendpointdiscovery.ChinaLabel
	ProviderCNName string `json:"providerCnName,omitempty"`
}

type EndpointAIAssets struct {
	Scans  []aiendpointdiscovery.AssetScan `json:"scans"`
	Agents []EndpointAIAgent               `json:"agents"`
	Models []EndpointAIModel               `json:"models"`
}

type EndpointAISkill struct {
	aiendpointdiscovery.Skill
	Change *EndpointAISkillChange `json:"change,omitempty"`
	Review *EndpointAIReview      `json:"review,omitempty"`
}

type EndpointAISkillChange struct {
	PreviousDigest string    `json:"previousDigest"`
	ChangedAt      time.Time `json:"changedAt"`
}

type EndpointAIObservation struct {
	ResultProtocol int                             `json:"resultProtocol"`
	SourceID       int64                           `json:"sourceId"`
	SourceName     string                          `json:"sourceName"`
	DeviceRef      string                          `json:"deviceRef"`
	OS             string                          `json:"os"`
	ObservedAt     time.Time                       `json:"observedAt"`
	ReceivedAt     time.Time                       `json:"receivedAt"`
	SourceActive   bool                            `json:"sourceActive"`
	Fresh          bool                            `json:"fresh"`
	ProcessScan    string                          `json:"processScan"`
	SkillScans     []aiendpointdiscovery.SkillScan `json:"skillScans"`
	Tools          []EndpointAITool                `json:"tools"`
	Skills         []EndpointAISkill               `json:"skills"`
	Assets         *EndpointAIAssets               `json:"assets,omitempty"`
}

type EndpointAIInventory struct {
	Items            []EndpointAIObservation `json:"items"`
	PublishedCatalog bool                    `json:"publishedCatalog"`
	CanReview        bool                    `json:"canReview"`
	ReadAt           time.Time               `json:"readAt"`
	HasMore          bool                    `json:"hasMore"`
	Limit            int                     `json:"limit"`
}

func (s *Store) ReceiveEndpointAIDiscovery(ctx context.Context, tokenDigest string, report aiendpointdiscovery.Report) (aiendpointdiscovery.ResultReceipt, error) {
	var receipt aiendpointdiscovery.ResultReceipt
	report.ObservedAt = report.ObservedAt.UTC().Truncate(time.Microsecond)
	now := time.Now()
	if report.ValidateResult() != nil || report.ObservedAt.Before(now.Add(-endpointAIReportMaxAge)) || report.ObservedAt.After(now.Add(5*time.Minute)) {
		return receipt, ErrInvalid
	}
	report.Tools = append([]string{}, report.Tools...)
	report.SkillScans = append([]aiendpointdiscovery.SkillScan{}, report.SkillScans...)
	report.Skills = append([]aiendpointdiscovery.Skill{}, report.Skills...)
	report.Assets = report.Assets.Canonical()
	slices.Sort(report.Tools)
	slices.SortFunc(report.SkillScans, func(a, b aiendpointdiscovery.SkillScan) int { return cmp.Compare(a.Runtime, b.Runtime) })
	slices.SortFunc(report.Skills, func(a, b aiendpointdiscovery.Skill) int {
		if order := cmp.Compare(a.Runtime, b.Runtime); order != 0 {
			return order
		}
		return cmp.Compare(a.Name, b.Name)
	})

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// This locks the source and rechecks both revocation and owner's membership.
		source, ws, _, err := operationsSourceActor(ctx, tx, "security_events", tokenDigest)
		if err != nil {
			return err
		}
		var previousAt, previousReceiptAt time.Time
		var previousDigest string
		var previousReport aiendpointdiscovery.Report
		var previousChanges map[string]EndpointAISkillChange
		err = tx.QueryRow(ctx, `SELECT observed_at,received_at,report_digest,report,skill_changes FROM plume.ai_endpoint_inventory WHERE source_id=$1 AND device_ref=$2 AND result_protocol=1`, source.ID, report.DeviceRef).Scan(&previousAt, &previousReceiptAt, &previousDigest, &previousReport, &previousChanges)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		digest := assessmentDigest(report)
		if err == nil {
			if report.ObservedAt.Before(previousAt) || (report.ObservedAt.Equal(previousAt) && digest != previousDigest) {
				return ErrConflict
			}
			if report.ObservedAt.Equal(previousAt) {
				receipt.ReceivedAt, receipt.Replayed = previousReceiptAt, true
				return nil
			}
		} else {
			if _, err = tx.Exec(ctx, `DELETE FROM plume.ai_endpoint_inventory WHERE source_id=$1 AND observed_at<$2`, source.ID, now.Add(-endpointAIRetention)); err != nil {
				return err
			}
			var count int
			if err = tx.QueryRow(ctx, `SELECT count(DISTINCT device_ref) FROM plume.ai_endpoint_inventory WHERE source_id=$1 AND device_ref<>$2`, source.ID, report.DeviceRef).Scan(&count); err != nil {
				return err
			}
			if count >= endpointAIDeviceLimit {
				return ErrRuntimeLimit
			}
		}
		changes := endpointAISkillChanges(report, previousReport, previousChanges)
		if err = tx.QueryRow(ctx, `
			INSERT INTO plume.ai_endpoint_inventory (workspace_id,source_id,device_ref,observed_at,report_digest,report,skill_changes,result_protocol)
			VALUES ($1,$2,$3,$4,$5,$6,$7,1) ON CONFLICT (source_id,device_ref,result_protocol) DO UPDATE
			SET observed_at=EXCLUDED.observed_at,received_at=clock_timestamp(),report_digest=EXCLUDED.report_digest,
				report=EXCLUDED.report,skill_changes=EXCLUDED.skill_changes
			RETURNING received_at
		`, ws, source.ID, report.DeviceRef, report.ObservedAt, digest, report, changes).Scan(&receipt.ReceivedAt); err != nil {
			return err
		}
		for _, change := range changes {
			if change.ChangedAt.Equal(report.ObservedAt) {
				if _, err = defenseHits(ctx, tx, ws, "inventory", source.ID, defenseBinding{}, []defenseHit{{Operation: "agent", Signal: "skill_changed", Outcome: "observed", ObservedAt: report.ObservedAt}}); err != nil {
					return err
				}
				break
			}
		}
		_, err = tx.Exec(ctx, `UPDATE plume.operations_sources SET last_seen=$2 WHERE id=$1`, source.ID, receipt.ReceivedAt)
		return err
	})
	if err == nil {
		receipt.Version, receipt.DeviceRef, receipt.ObservedAt = 1, report.DeviceRef, report.ObservedAt
	}
	return receipt, storeError(err)
}

func (s *Store) EndpointAIInventory(ctx context.Context, ws, actor int64) (EndpointAIInventory, error) {
	out := EndpointAIInventory{Items: []EndpointAIObservation{}, Limit: endpointAIListLimit}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, ws, actor, false)
		if err != nil {
			return err
		}
		out.CanReview = checkEditor(role)
		out.ReadAt = time.Now().UTC()
		published, _, err := publishedAISecurityCatalog(ctx, tx, ws)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		out.PublishedCatalog = err == nil
		registered := make(map[string]bool, len(published.Applications))
		for _, app := range published.Applications {
			if app.Enabled {
				registered[app.ID] = true
			}
		}

		rows, err := tx.Query(ctx, `
			SELECT x.source_id,x.device_ref,x.result_protocol,x.observed_at,x.received_at,x.report,x.skill_changes,
				s.revoked_at IS NULL AND EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner')
			FROM plume.current_ai_endpoint_inventory x JOIN plume.operations_sources s ON s.workspace_id=x.workspace_id AND s.id=x.source_id
			WHERE x.workspace_id=$1 AND x.observed_at >= $2
			ORDER BY x.observed_at DESC,x.source_id DESC,x.device_ref LIMIT $3
		`, ws, out.ReadAt.Add(-endpointAIRetention), out.Limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(out.Items) == out.Limit {
				out.HasMore = true
				break
			}
			var report aiendpointdiscovery.Report
			var changes map[string]EndpointAISkillChange
			var item EndpointAIObservation
			if err = rows.Scan(&item.SourceID, &item.DeviceRef, &item.ResultProtocol, &item.ObservedAt, &item.ReceivedAt, &report, &changes, &item.SourceActive); err != nil {
				return err
			}
			item.SourceName = operationsSourceLabel(item.SourceID)
			if item.ResultProtocol == 0 {
				report.Assets = nil
				// A legacy name can already look like a private alias. Retain
				// coverage counts without exposing names or unkeyed digests.
				for i := range report.Skills {
					report.Skills[i].Name = fmt.Sprintf("legacy-skill-%d", i+1)
					report.Skills[i].MarkerDigest = ""
				}
				changes = nil
				err = report.Validate()
			} else {
				err = report.ValidateResult()
			}
			valid := err == nil && report.DeviceRef == item.DeviceRef
			if !valid {
				report = aiendpointdiscovery.Report{OS: "other", ProcessScan: aiendpointdiscovery.Unavailable, SkillScans: []aiendpointdiscovery.SkillScan{}}
			}
			item.OS, item.ProcessScan = report.OS, report.ProcessScan
			item.SkillScans = report.SkillScans
			if assets := report.Assets; assets != nil {
				item.Assets = &EndpointAIAssets{Scans: assets.Scans, Models: make([]EndpointAIModel, 0, len(assets.Models)), Agents: []EndpointAIAgent{}}
				for _, m := range assets.Models {
					item.Assets.Models = append(item.Assets.Models, EndpointAIModel{
						Model: m, ChinaLabel: aiendpointdiscovery.ChinaModel(m.Family),
						ProviderCNName: aiendpointdiscovery.ChinaProvider(m.Provider),
					})
				}
				for _, a := range assets.Agents {
					item.Assets.Agents = append(item.Assets.Agents, EndpointAIAgent{
						Agent: a, Name: aiendpointdiscovery.ToolName(a.ID), Category: aiendpointdiscovery.ToolCategory(a.ID),
						ChinaLabel: aiendpointdiscovery.ChinaTool(a.ID),
					})
				}
			}
			item.Skills = make([]EndpointAISkill, 0, len(report.Skills))
			for _, skill := range report.Skills {
				itemSkill := EndpointAISkill{Skill: skill}
				if change, ok := changes[endpointSkillKey(skill)]; ok && !change.ChangedAt.IsZero() && len(change.PreviousDigest) == 64 && strings.Trim(change.PreviousDigest, "0123456789abcdef") == "" {
					itemSkill.Change = &change
				}
				item.Skills = append(item.Skills, itemSkill)
			}
			item.Fresh = item.ResultProtocol == 1 && valid && !item.ObservedAt.Before(out.ReadAt.Add(-endpointAIFreshAge))
			item.Tools = make([]EndpointAITool, 0, len(report.Tools))
			for _, id := range report.Tools {
				management := "unverified"
				if registered[id] {
					management = "registered"
				} else if out.PublishedCatalog {
					management = "unmanaged"
				}
				item.Tools = append(item.Tools, EndpointAITool{
					ID: id, Name: aiendpointdiscovery.ToolName(id), Category: aiendpointdiscovery.ToolCategory(id),
					Management: management, ChinaLabel: aiendpointdiscovery.ChinaTool(id),
				})
			}
			out.Items = append(out.Items, item)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		return endpointAIReviews(ctx, tx, ws, &out)
	})
	return out, storeError(err)
}

func endpointSkillKey(skill aiendpointdiscovery.Skill) string {
	return skill.Runtime + "/" + skill.Name
}

func endpointAISkillChanges(report, previous aiendpointdiscovery.Report, previousChanges map[string]EndpointAISkillChange) map[string]EndpointAISkillChange {
	prior := make(map[string]string, len(previous.Skills))
	for _, skill := range previous.Skills {
		prior[endpointSkillKey(skill)] = skill.MarkerDigest
	}
	changes := make(map[string]EndpointAISkillChange)
	for _, skill := range report.Skills {
		key := endpointSkillKey(skill)
		if skill.MarkerDigest == "" || prior[key] == "" {
			continue
		}
		if prior[key] != skill.MarkerDigest {
			changes[key] = EndpointAISkillChange{PreviousDigest: prior[key], ChangedAt: report.ObservedAt}
		} else if change, ok := previousChanges[key]; ok {
			changes[key] = change
		}
	}
	return changes
}
