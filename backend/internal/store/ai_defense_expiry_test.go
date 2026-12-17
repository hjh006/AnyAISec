package store

import (
	"errors"
	"testing"
	"time"
)

func TestDefenseOwnerAndExpiry(t *testing.T) {
	f, in := gatewayTestSetup(t, 10000, 100, 10000)
	s, ws, actor, ctx := f.repo, f.ws.ID, f.user.ID, t.Context()
	resolve := func() (GatewayIdentity, error) {
		return s.ResolveGateway(ctx, GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: in.TokenHash})
	}
	ident, err := resolve()
	defenseOK(t, err)
	cred := ident.CredentialID
	proposal := DefenseProposal{Settings: DefenseSettings{
		Mode: "protect", Isolate: true, RepairText: true, Credentials: []int64{cred},
		WindowMinutes: 5, Threshold: 2, HoldMinutes: 2, HourlyLimit: 1,
	}}
	preview, err := s.PreviewDefense(ctx, ws, actor, proposal)
	defenseOK(t, err)
	proposal.Confirmation = preview.Confirmation
	policy, err := s.SaveDefense(ctx, ws, actor, proposal)
	defenseOK(t, err)
	if _, err = s.SaveDefense(ctx, ws, actor, proposal); !errors.Is(err, ErrConflict) {
		t.Fatal("replayed policy confirmation", err)
	}
	role := func(name string) {
		t.Helper()
		tag, err := f.pool.Exec(ctx, `UPDATE plume.memberships SET role=$3 WHERE workspace_id=$1 AND user_id=$2`, ws, actor, name)
		defenseOK(t, err)
		if tag.RowsAffected() != 1 {
			t.Fatal("missing member")
		}
	}
	// If a policy can no longer be verified, a protected credential must
	// never fall back to a clear-text request.
	role("operator")
	if _, err = resolve(); !errors.Is(err, ErrForbidden) {
		t.Fatal("stale repair allowed", err)
	}
	role("owner")
	current, err := resolve()
	defenseOK(t, err)
	if current.RepairRevision != policy.Revision {
		t.Fatal("repair lost", current.RepairRevision)
	}
	submit := func(first int) {
		t.Helper()
		for i := range 2 {
			v, proof := defenseDenial(in, cred, ident.ConfigRevision, first+i, time.Now())
			_, err := s.ReceiveGatewayResultWithProof(ctx, f.ws.Slug, v, proof)
			defenseOK(t, err)
		}
	}
	submit(10)
	if _, err = resolve(); !errors.Is(err, ErrForbidden) {
		t.Fatal("hold ignored", err)
	}
	view, err := s.DefenseOverview(ctx, ws, actor)
	defenseOK(t, err)
	if len(view.Holds) != 1 {
		t.Fatal(view.Holds)
	}
	hold := view.Holds[0]
	item, err := s.DefenseCaseDetail(ctx, ws, actor, hold.CaseID, 0)
	defenseOK(t, err)
	release := DefenseCommand{Revision: item.Item.Revision, Action: "release", CredentialID: cred, HoldID: hold.ID}
	role("operator")
	if err = s.ActOnDefenseCase(ctx, ws, actor, hold.CaseID, release); !errors.Is(err, ErrForbidden) {
		t.Fatal("operator lifted hold", err)
	}
	role("owner")
	// No worker or manual release is needed for the gate to honour the TTL.
	_, err = f.pool.Exec(ctx, `UPDATE plume.ai_defense_holds SET started_at=clock_timestamp()-interval '121 seconds',until_at=clock_timestamp()-interval '1 second' WHERE id=$1 AND workspace_id=$2`, hold.ID, ws)
	defenseOK(t, err)
	current, err = resolve()
	defenseOK(t, err)
	if current.RepairRevision != policy.Revision {
		t.Fatal("expiry disabled repair")
	}
	if err = s.ActOnDefenseCase(ctx, ws, actor, hold.CaseID, release); !errors.Is(err, ErrConflict) {
		t.Fatal("released an expired hold", err)
	}
	for range 2 {
		defenseOK(t, s.MaintainDefense(ctx))
	}
	expectActions := func(action string, want int) {
		t.Helper()
		var count int
		defenseOK(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_defense_actions WHERE workspace_id=$1 AND credential_id=$2 AND action=$3`, ws, cred, action).Scan(&count))
		if count != want {
			t.Fatalf("%s: got %d want %d", action, count, want)
		}
	}
	expectActions("expired", 1)
	expectActions("release", 0)
	submit(20)
	expectActions("hourly_limit", 0)
	_, err = resolve()
	defenseOK(t, err)
	// Move the first hold outside the cooldown but keep it in the same hour.
	_, err = f.pool.Exec(ctx, `UPDATE plume.ai_defense_holds SET started_at=clock_timestamp()-interval '8 minutes',
        until_at=clock_timestamp()-interval '6 minutes',released_at=clock_timestamp()-interval '6 minutes'
        WHERE id=$1 AND workspace_id=$2`, hold.ID, ws)
	defenseOK(t, err)
	submit(30)
	submit(40)
	_, err = resolve()
	defenseOK(t, err)
	expectActions("automatic_hold", 1)
	expectActions("hourly_limit", 1)
}
