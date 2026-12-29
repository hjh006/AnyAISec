package httpapi

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
)

func TestCrossChannelTransferOwnershipAndExpiry(t *testing.T) {
	c, other := newContractClient(t), newContractClient(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	sources := []int64{}
	tokens := []string{}
	for i := range 3 {
		token, e := sessionToken()
		must(e)
		token = runtimeTokenPrefix + token
		source, e := c.repo.CreateOperationsSource(ctx, c.ws.ID, c.owner.ID, store.OperationsSourceInput{Name: fmt.Sprintf("DLP pilot %d", i), Kind: "security_events", OwnerTeam: "Security"}, sessionHash(token))
		must(e)
		sources = append(sources, source.ID)
		tokens = append(tokens, token)
	}
	key := bytes.Repeat([]byte{8}, 32)
	path := "/data-security/transfers"
	domain := path + "/domains"
	ref := func(seq int, hash string) *datasafety.TransferReference {
		r, e := datasafety.NewTransferReference(key, fmt.Sprintf("%032x", seq), strings.Repeat(hash, 64))
		must(e)
		return &r
	}
	consent := store.TransferDomainCommand{Action: "register", Sources: sources[:2], Days: 2, KeyRef: ref(1, "a").KeyRef}
	c.call("POST", domain, consent, c.viewerCookie, 403)
	other.call("POST", domain, consent, other.cookie, 400)
	bad := consent
	bad.KeyRef = strings.Repeat("a", 64)
	c.call("POST", domain, bad, c.cookie, 400)
	bad = consent
	bad.Sources = []int64{sources[0], sources[0]}
	c.call("POST", domain, bad, c.cookie, 400)
	registered := contractDecode[map[string]int64](t, c.call("POST", domain, consent, c.cookie, 200))
	c.call("POST", domain, consent, c.cookie, 409)
	now := time.Now().UTC()
	send := func(src, n int, channel, capture string, v *datasafety.TransferReference, at time.Time, status int) store.OperationsSecurityEvent {
		t.Helper()
		input := store.SecurityEventInput{DataContext: &datasafety.Context{Kind: "endpoint", Channel: channel, Operation: "copy", Categories: []string{"email"}, Capture: capture, Enforcement: "blocked"}, EventID: fmt.Sprintf("transfer-%d", n), Transfer: v, Outcome: "observed", ObservedAt: at, Category: "data_leak", Rule: "dlp:blocked", Severity: "high", Count: 1, WindowSeconds: 1}
		in, e := store.ProjectExternalEvent(input, store.EventCredentialKey(tokens[src]), "source", time.Now())
		must(e)
		w := identityHTTPRequest(t, c.handler, "POST", securityEventsPath, gatewayHTTPJSON(t, in), nil, tokens[src], status)
		if status != 200 {
			return store.OperationsSecurityEvent{}
		}
		return contractDecode[struct {
			Event store.OperationsSecurityEvent `json:"event"`
		}](t, w).Event
	}
	get := func(id int64) store.TransferReview {
		t.Helper()
		suffix := ""
		if id > 0 {
			suffix = fmt.Sprintf("?event=%d", id)
		}
		return contractDecode[store.TransferReview](t, c.call("GET", path+suffix, nil, c.viewerCookie, 200))
	}
	pending := func() int {
		var n int
		must(c.pool.QueryRow(ctx, `SELECT count(*) FROM plume.security_work_items WHERE workspace_id=$1 AND kind='transfer'`, c.ws.ID).Scan(&n))
		return n
	}
	a := send(0, 1, "file_copy", "complete", ref(1, "a"), now, 200)
	if a.TransferAttached == nil || !*a.TransferAttached || get(a.ID).Trails[0].Status != "single_channel" || pending() != 0 {
		t.Fatal("single channel", a)
	}
	other.call("GET", path+fmt.Sprintf("?event=%d", a.ID), nil, other.cookie, 404)
	c.call("GET", path+"?event=0", nil, c.cookie, 400)
	unrelated := send(2, 2, "web_upload", "complete", ref(1, "a"), now, 200)
	if unrelated.TransferAttached == nil || *unrelated.TransferAttached || pending() != 0 {
		t.Fatal("unregistered source")
	}
	b := send(1, 3, "web_upload", "complete", ref(1, "a"), now.Add(time.Second), 200)
	if replay := send(1, 3, "web_upload", "complete", ref(1, "a"), now.Add(time.Second), 200); replay.ID != b.ID || replay.TransferAttached == nil || !*replay.TransferAttached {
		t.Fatal("lost receipt")
	}
	send(1, 3, "web_upload", "complete", ref(1, "b"), now.Add(time.Second), 409)
	page := get(0)
	if pending() != 1 || len(page.Domains) != 1 || page.Domains[0].KeyRef != consent.KeyRef || len(page.Trails) != 1 || page.Trails[0].Status != "correlated" || len(page.Trails[0].Steps) != 2 || page.Trails[0].ReportedCompleted != 0 || page.Trails[0].Blocked != 2 {
		t.Fatal("bad transfer summary", page)
	}
	var leaked bool
	must(c.pool.QueryRow(ctx, `SELECT metadata ? 'transfer' FROM plume.operations_security_events WHERE id=$1`, a.ID).Scan(&leaked))
	if leaked {
		t.Fatal("correlation data stored on public incident")
	}
	send(0, 4, "file_copy", "complete", ref(2, "b"), now, 200)
	mismatch := send(1, 5, "mail", "complete", ref(2, "c"), now, 200)
	if get(mismatch.ID).Trails[0].Status != "content_conflict" || pending() != 1 {
		t.Fatal("different contents linked")
	}
	send(0, 6, "file_copy", "partial", ref(3, "c"), now, 200)
	partial := send(1, 7, "im", "complete", ref(3, "c"), now, 200)
	if get(partial.ID).Trails[0].Status != "incomplete" || pending() != 1 {
		t.Fatal("incomplete linked")
	}
	checkTransferExecutables(t, c, tokens, key, consent.KeyRef, get, pending)
	must(c.repo.RevokeOperationsSource(ctx, c.ws.ID, c.owner.ID, sources[1]))
	if get(a.ID).Trails[0].Status != "historical" {
		t.Fatal("revoked source considered active")
	}
	revoke := store.TransferDomainCommand{Action: "revoke", ID: registered["id"], KeyRef: consent.KeyRef}
	c.call("POST", domain, revoke, c.cookie, 200)
	c.call("POST", domain, revoke, c.cookie, 409)
	if ignored := send(0, 8, "mail", "complete", ref(1, "a"), time.Now(), 200); ignored.TransferAttached == nil || *ignored.TransferAttached {
		t.Fatal("accepted revoked link")
	}
	if get(0).Domains[0].Current {
		t.Fatal("domain still active")
	}
	_, e := c.pool.Exec(ctx, `UPDATE plume.transfer_observations SET observed_at=now()-interval '4000 days' WHERE workspace_id=$1`, c.ws.ID)
	must(e)
	c.call("GET", path+fmt.Sprintf("?event=%d", a.ID), nil, c.cookie, 404)
	_, e = c.repo.MaintainSecurityWork(ctx)
	must(e)
	var n int
	must(c.pool.QueryRow(ctx, `SELECT count(*) FROM plume.transfer_observations WHERE workspace_id=$1`, c.ws.ID).Scan(&n))
	if n != 0 {
		t.Fatal("unpruned trace refs")
	}
}
