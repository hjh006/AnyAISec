package store

import (
	"bytes"
	"testing"
	"time"
)

func TestClassificationDeliveryClaimReplaysActiveLease(t *testing.T) {
	f := newOperationsFixture(t)
	ctx, repo := f.ctx, f.repo
	targetToken := operationsTestDigest(f.slug + "-delivery")
	sourceToken := operationsTestDigest(f.slug + "-events")
	_, err := repo.SaveClassificationDeliveryTarget(ctx, f.workspace.ID, f.owner.ID, 0, ClassificationDeliveryTargetInput{
		Name: "Synthetic receiver", Endpoint: "https://receiver.invalid/results", Enabled: true, AutoEvents: true,
	}, targetToken, false)
	f.must(t, err)
	_, err = repo.CreateOperationsSource(ctx, f.workspace.ID, f.owner.ID, OperationsSourceInput{
		Name: "Synthetic source", Kind: "security_events", OwnerTeam: "Security",
	}, sourceToken)
	f.must(t, err)
	for _, name := range []string{"first", "second"} {
		_, _, err = repo.ReceiveSecurityEvent(ctx, sourceToken, SecurityEventInput{
			EventID: name, ObservedAt: time.Now().UTC(), Category: "config", Rule: "fixture." + name,
			Severity: "high", Count: 1, WindowSeconds: 60,
		})
		f.must(t, err)
	}

	type result struct {
		claim *ClassificationDeliveryClaim
		err   error
	}
	lease := operationsTestDigest("fixture claim")
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			claim, err := repo.ClaimClassificationDelivery(ctx, targetToken, lease)
			results <- result{claim, err}
		}()
	}
	close(start)
	first, replay := <-results, <-results
	f.must(t, first.err)
	f.must(t, replay.err)
	if first.claim == nil || replay.claim == nil {
		t.Fatal("duplicate active claim returned an empty queue")
	}
	if first.claim.ID != replay.claim.ID || replay.claim.Attempts != 1 ||
		!first.claim.LeaseUntil.Equal(replay.claim.LeaseUntil) || !bytes.Equal(first.claim.Payload, replay.claim.Payload) {
		t.Fatalf("one nonce must return one unchanged lease, got delivery IDs %d and %d", first.claim.ID, replay.claim.ID)
	}
	second, err := repo.ClaimClassificationDelivery(ctx, targetToken, operationsTestDigest("distinct claim"))
	f.must(t, err)
	if second == nil || second.ID == first.claim.ID || second.Attempts != 1 {
		t.Fatal("a distinct nonce must still be able to claim the other job")
	}
	_, err = f.pool.Exec(ctx, "UPDATE plume.classification_deliveries SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1", first.claim.ID)
	f.must(t, err)
	expired, err := repo.ClaimClassificationDelivery(ctx, targetToken, lease)
	f.must(t, err)
	if expired != nil {
		t.Fatal("replaying a known expired nonce must not renew its lease")
	}
	_, err = repo.ReceiveClassificationDelivery(ctx, targetToken, ClassificationDeliveryReceipt{
		DeliveryID: second.ID, LeaseID: second.LeaseID, PayloadDigest: second.PayloadDigest, Status: "accepted",
	})
	f.must(t, err)
	finished, err := repo.ClaimClassificationDelivery(ctx, targetToken, second.LeaseID)
	f.must(t, err)
	if finished != nil {
		t.Fatal("replaying an acknowledged nonce must not consume waiting work")
	}
	reclaimed, err := repo.ClaimClassificationDelivery(ctx, targetToken, operationsTestDigest("after expiry"))
	f.must(t, err)
	if reclaimed == nil || reclaimed.ID != first.claim.ID || reclaimed.Attempts != 2 || reclaimed.LeaseID == lease {
		t.Fatal("expired work was not available to a new lease")
	}
	_, err = repo.ReceiveClassificationDelivery(ctx, targetToken, ClassificationDeliveryReceipt{
		DeliveryID: first.claim.ID, LeaseID: lease, PayloadDigest: first.claim.PayloadDigest, Status: "accepted",
	})
	f.want(t, err, ErrConflict)
}
