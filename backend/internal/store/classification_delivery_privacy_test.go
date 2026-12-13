package store

import (
	"bytes"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"testing"
)

func TestClassificationDeliveryLegacySnapshotNeverLeavesOutbox(t *testing.T) {
	f := newOperationsFixture(t)
	ctx := f.ctx
	token := operationsTestDigest(f.slug + "-receiver")
	target, err := f.repo.SaveClassificationDeliveryTarget(ctx, f.workspace.ID, f.owner.ID, 0, ClassificationDeliveryTargetInput{
		Name: "Fixture", Endpoint: "https://example.invalid/hook", Enabled: true,
	}, token, false)
	f.must(t, err)
	const marker = "private-legacy-fixture"
	snapshots := map[string]json.RawMessage{
		"classification_publication": json.RawMessage(`{"id":14,"status":"published","creator":"private-legacy-fixture","title":"private-legacy-fixture","reviewNote":"private-legacy-fixture","items":[{"asset":{"id":3,"name":"private-legacy-fixture","category":"personal","businessLevel":"internal","statutoryCategory":"general"},"revision":2,"taxonomy":{"name":"private-legacy-fixture"},"facts":{"fields":["private-legacy-fixture"]}}]}`),
		"security_event":             json.RawMessage(`{"eventId":"private-legacy-fixture","rule":"private-legacy-fixture","severity":"high","category":"config","outcome":"observed","service":"private-legacy-fixture","route":"/private-legacy-fixture","count":4,"windowSeconds":60,"observedAt":"2026-12-01T00:00:00Z"}`),
	}
	for kind, snapshot := range snapshots {
		t.Run(kind, func(t *testing.T) {
			var id int64
			err := f.pool.QueryRow(ctx, `INSERT INTO plume.classification_deliveries(workspace_id,target_id,target_revision,target_name,target_endpoint,resource_kind,resource_id,payload_digest,created_by)
				VALUES ($1,$2,1,'Fixture',$3,$4,14,repeat('0',64),$5) RETURNING id`, f.workspace.ID, target.ID, target.Endpoint, kind, f.owner.ID).Scan(&id)
			f.must(t, err)
			raw, err := json.Marshal(map[string]any{"schemaVersion": "scarlet-evidence-delivery-v1", "deliveryId": id, "resourceKind": kind, "resourceId": 14, "snapshotDigest": operationsTestDigest(marker), "snapshot": snapshot})
			f.must(t, err)
			original, archivedDigest, err := CanonicalClassificationDelivery(raw)
			f.must(t, err)
			_, err = f.pool.Exec(ctx, "UPDATE plume.classification_deliveries SET payload=$2,payload_digest=$3 WHERE id=$1", id, original, archivedDigest)
			f.must(t, err)
			lease := operationsTestDigest(kind + "-lease")
			claim, err := f.repo.ClaimClassificationDelivery(ctx, token, lease)
			f.must(t, err)
			if claim == nil || claim.ID != id || bytes.Contains(claim.Payload, []byte(marker)) {
				t.Fatal("legacy free text reached the machine claim")
			}
			var result struct {
				SchemaVersion  string
				Snapshot       json.RawMessage
				SnapshotDigest string
			}
			f.must(t, json.Unmarshal(claim.Payload, &result))
			_, snapshotHash, err := CanonicalClassificationDelivery(result.Snapshot)
			f.must(t, err)
			_, hash, err := CanonicalClassificationDelivery(claim.Payload)
			f.must(t, err)
			if result.SchemaVersion != "scarlet-evidence-delivery-v2" || result.SnapshotDigest != snapshotHash || hash != claim.PayloadDigest || hash == archivedDigest || !MatchesClassificationDeliveryResult(claim.Payload, claim.ClassificationDelivery) {
				t.Fatal("result or payload digest not bound to the projected bytes")
			}
			var preserved bool
			f.must(t, f.pool.QueryRow(ctx, "SELECT strpos(payload::text,$2)>0 AND payload_digest=$3 FROM plume.classification_deliveries WHERE id=$1", id, marker, archivedDigest).Scan(&preserved))
			if !preserved {
				t.Fatal("historical frozen record changed")
			}
			replay, err := f.repo.ClaimClassificationDelivery(ctx, token, lease)
			f.must(t, err)
			if replay == nil || !bytes.Equal(replay.Payload, claim.Payload) || replay.Attempts != 1 {
				t.Fatal("projected claim replay changed")
			}
			receipt := ClassificationDeliveryReceipt{DeliveryID: id, LeaseID: lease, PayloadDigest: hash, Status: "failed", ErrorCode: "transport"}
			_, err = f.repo.ReceiveClassificationDelivery(ctx, token, receipt)
			f.must(t, err)
			f.must(t, pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
				_, err := enqueueClassificationDelivery(ctx, tx, f.workspace.ID, f.owner.ID, target.ID, kind, 14, snapshot)
				return err
			}))
			retryLease := operationsTestDigest(kind + "-retry")
			retry, err := f.repo.ClaimClassificationDelivery(ctx, token, retryLease)
			f.must(t, err)
			if retry == nil || retry.ID != id || retry.Attempts != 2 || !bytes.Equal(retry.Payload, claim.Payload) || retry.PayloadDigest != hash {
				t.Fatal("manual retry changed the frozen result or receiver identity")
			}
			receipt = ClassificationDeliveryReceipt{DeliveryID: id, LeaseID: retryLease, PayloadDigest: hash, Status: "accepted"}
			for range 2 {
				saved, err := f.repo.ReceiveClassificationDelivery(ctx, token, receipt)
				f.must(t, err)
				if saved.Status != "accepted" || saved.PayloadDigest != hash {
					t.Fatal("projected receipt changed")
				}
			}
			next, err := f.repo.ClaimClassificationDelivery(ctx, token, operationsTestDigest(kind+"-after-accept"))
			f.must(t, err)
			if next != nil {
				t.Fatal("accepted immutable delivery became eligible again")
			}
			// Represent an active lease issued before upgrade on a separate legacy row.
			var oldID int64
			oldLease := operationsTestDigest(kind + "-prior-active")
			err = f.pool.QueryRow(ctx, `INSERT INTO plume.classification_deliveries(workspace_id,target_id,target_revision,target_name,target_endpoint,resource_kind,resource_id,payload_digest,created_by,status,lease_id,lease_until,attempts)
				VALUES ($1,$2,1,'Fixture',$3,$4,15,repeat('0',64),$5,'delivering',$6,now()+interval '1 minute',1) RETURNING id`, f.workspace.ID, target.ID, target.Endpoint, kind, f.owner.ID, oldLease).Scan(&oldID)
			f.must(t, err)
			raw, err = json.Marshal(map[string]any{"schemaVersion": "scarlet-evidence-delivery-v1", "deliveryId": oldID, "resourceKind": kind, "resourceId": 15, "snapshotDigest": operationsTestDigest(marker), "snapshot": snapshot})
			f.must(t, err)
			original, archivedDigest, err = CanonicalClassificationDelivery(raw)
			f.must(t, err)
			_, err = f.pool.Exec(ctx, "UPDATE plume.classification_deliveries SET payload=$2,payload_digest=$3 WHERE id=$1", oldID, original, archivedDigest)
			f.must(t, err)
			prior, err := f.repo.ClaimClassificationDelivery(ctx, token, oldLease)
			f.must(t, err)
			if prior != nil {
				t.Fatal("active pre-upgrade lease exposed the old payload again")
			}
			oldReceipt := ClassificationDeliveryReceipt{DeliveryID: oldID, LeaseID: oldLease, PayloadDigest: archivedDigest, Status: "accepted"}
			for range 2 {
				saved, err := f.repo.ReceiveClassificationDelivery(ctx, token, oldReceipt)
				f.must(t, err)
				if saved.PayloadDigest != archivedDigest || saved.Status != "accepted" {
					t.Fatal("pre-upgrade receipt lost its commitment")
				}
			}
		})
	}
}
