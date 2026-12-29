package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/workloadidentity"
)

func possessionPKI(t *testing.T) (*tls.Config, tls.Certificate, tls.Certificate) {
	t.Helper()
	now := time.Now()
	caPub, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Synthetic workload authority"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	caRaw, err := x509.CreateCertificate(rand.Reader, ca, ca, caPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(t.TempDir(), "workload-ca.pem")
	if err = os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caRaw}), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := workloadidentity.ClientTLS(caPath)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(serial int64) tls.Certificate {
		t.Helper()
		pub, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		// An identical common name cannot substitute for the bound leaf.
		leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "test-service"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(20 * time.Minute), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		raw, e := x509.CreateCertificate(rand.Reader, leaf, ca, pub, caKey)
		if e != nil {
			t.Fatal(e)
		}
		return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key}
	}
	return config, issue(2), issue(3)
}

func possessionListener(t *testing.T, config *tls.Config, handler http.Handler) (string, func(...tls.Certificate) *http.Client) {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = config.Clone()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL, func(certs ...tls.Certificate) *http.Client {
		transport := srv.Client().Transport.(*http.Transport).Clone()
		transport.TLSClientConfig.Certificates = certs
		t.Cleanup(transport.CloseIdleConnections)
		return &http.Client{Transport: transport, Timeout: 10 * time.Second}
	}
}

// The client must demonstrate possession at the API and gateway. Both use
// production handlers on loopback HTTPS. No model or external services run.
func TestGatewayWorkloadPossessionExchangeDiscoveryRotationAndRenewal(t *testing.T) {
	f, _, _, _, static, initial := taskLeaseHTTPSetup(t)
	ctx := t.Context()
	cfg, first, rotated := possessionPKI(t)
	origin, clients := possessionListener(t, cfg, f.handler)
	plain, alice, bob := clients(), clients(first), clients(rotated)
	enc := base64.RawURLEncoding.EncodeToString
	thumbprint := func(cert tls.Certificate) string {
		h := sha256.Sum256(cert.Certificate[0])
		return enc(h[:])
	}
	a, b := thumbprint(first), thumbprint(rotated)
	call := func(client *http.Client, method, url, token, body string, status int) []byte {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Forwarded-Client-Cert", a)
		r.Header.Set("X-Scarlet-Client-Thumbprint", a)
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		result, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s status %d, want %d", r.URL.Path, resp.StatusCode, status)
		}
		if strings.Contains(string(result), token) || strings.Contains(string(result), a) || strings.Contains(string(result), b) {
			t.Fatal("request credential or certificate reference escaped")
		}
		return result
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	in := store.GatewayWorkloadInput{Name: "Synthetic proof", ApplicationID: "app", Issuer: "https://issuer.example.invalid", Audience: "scarlet-workload:" + f.ws.Slug, Subject: "agent/test", MaxTTLSeconds: 120,
		RequireMTLS: true, SpearScope: "dedicated", JWKS: json.RawMessage(`{"keys":[{"kty":"OKP","crv":"Ed25519","alg":"EdDSA","use":"sig","kid":"m1","x":"` + enc(pub) + `"}]}`)}
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-gateway"
	bad := in
	bad.SpearScope = "unknown"
	identityHTTPRequest(t, f.handler, "POST", base+"/workloads", gatewayHTTPJSON(t, bad), f.cookie, "", 400)
	created := identityHTTPRequest(t, f.handler, "POST", base+"/workloads", gatewayHTTPJSON(t, in), f.cookie, "", 201)
	var binding store.GatewayWorkloadBinding
	if err = json.Unmarshal(created.Body.Bytes(), &binding); err != nil || !binding.RequireMTLS || binding.SpearScope != "dedicated" {
		t.Fatal("binding lost its mTLS or containment policy")
	}
	assertion := func(jti, thumb string, lifetime int64) string {
		now := time.Now().Unix()
		claims := map[string]any{"iss": in.Issuer, "aud": in.Audience, "sub": in.Subject, "iat": now, "exp": now + lifetime, "jti": jti}
		if thumb != "" {
			claims["cnf"] = map[string]string{"x5t#S256": thumb}
		}
		raw := enc([]byte(`{"alg":"EdDSA","kid":"m1","typ":"JWT"}`)) + "." + enc([]byte(gatewayHTTPJSON(t, claims)))
		return raw + "." + enc(ed25519.Sign(key, []byte(raw)))
	}
	exchange := func(client *http.Client, jwt string, want int) store.GatewayWorkloadToken {
		t.Helper()
		result := call(client, "POST", origin+base+"/workload-token", jwt, gatewayHTTPJSON(t, map[string]int64{"bindingId": binding.ID}), want)
		var issued store.GatewayWorkloadToken
		if want == 200 && (json.Unmarshal(result, &issued) != nil || issued.Token == "") {
			t.Fatal("missing workload credential")
		}
		return issued
	}
	signed := assertion("proof-1", a, 60)
	exchange(plain, signed, 401)
	exchange(bob, signed, 401)
	exchange(alice, assertion("proof-missing", "", 60), 401)
	old := exchange(alice, signed, 200)
	if !old.MTLSBound {
		t.Fatal("missing possession marker")
	}
	exchange(alice, signed, 409)
	if _, err = f.repo.ResolveGateway(ctx, store.GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: sessionHash(old.Token)}); !errors.Is(err, store.ErrForbidden) {
		t.Fatal("plain token hash resolved a certificate-bound identity")
	}
	var catalog aisecurity.Config
	if err = f.pool.QueryRow(ctx, `SELECT published_configuration FROM plume.ai_security_configurations WHERE workspace_id=$1`, f.ws.ID).Scan(&catalog); err != nil {
		t.Fatal(err)
	}
	journal, err := aisecurity.OpenReplayJournal(filepath.Join(t.TempDir(), "replay"))
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	resolve := func(c context.Context, hash string, models bool) (store.GatewayIdentity, error) {
		return f.repo.ResolveGateway(c, store.GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: hash, ModelDiscovery: models})
	}
	gateway, err := aisecurity.NewGateway(aisecurity.GatewayOptions{
		Runtime: aisecurity.RuntimeOptions{
			Catalog: func(context.Context) (aisecurity.Config, error) { return catalog, nil },
			Authenticate: func(c context.Context, hash string) (aisecurity.Identity, error) {
				identity, e := resolve(c, hash, false)
				return aisecurity.Identity{ApplicationID: identity.ApplicationID, PrincipalID: identity.PrincipalID}, e
			},
			Audit:   func(context.Context, aisecurity.AuditRecord) error { return nil },
			Journal: journal, AllowLoopback: true, Targets: map[string]aisecurity.Target{"model-endpoint": {URL: "http://127.0.0.1:9"}},
		},
		DiscoverModels: func(c context.Context, _ aisecurity.Identity, hash, _ string) ([]string, error) {
			v, e := resolve(c, hash, true)
			if e != nil || v.ModelIDs == nil {
				return nil, store.ErrForbidden
			}
			return *v.ModelIDs, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	edge, edgeClients := possessionListener(t, cfg, gateway)
	list := edge + "/v1/models"
	noCert, original, other := edgeClients(), edgeClients(first), edgeClients(rotated)
	call(noCert, "GET", list, old.Token, "", 401)
	call(other, "GET", list, old.Token, "", 401)
	call(original, "GET", list, strings.TrimSuffix(old.Token, workloadidentity.BoundSuffix), "", 401)
	call(original, "GET", list, old.Token, "", 200)
	call(noCert, "GET", list, static, "", 200)
	call(other, "GET", list, static, "", 200)

	// A new signed assertion can rotate the client certificate. The old
	// connection cannot use the new token even during legitimate overlap.
	taskIn := initial.GatewayTaskInput
	taskIn.CredentialID = old.Credential.ID
	task, err := f.repo.CreateGatewayTask(ctx, f.ws.ID, f.owner.ID, taskIn)
	if err != nil {
		t.Fatal(err)
	}
	fresh := exchange(bob, assertion("proof-2", b, 120), 200)
	call(original, "GET", list, fresh.Token, "", 401)
	call(other, "GET", list, fresh.Token, "", 200)
	renewURL := origin + base + "/tasks/" + task.ID + "/credential-renewal"
	call(plain, "GET", renewURL, fresh.Token, "", 401)
	call(alice, "GET", renewURL, fresh.Token, "", 403)
	var view store.TaskLeaseView
	if err = json.Unmarshal(call(bob, "GET", renewURL, fresh.Token, "", 200), &view); err != nil {
		t.Fatal(err)
	}
	renew := gatewayHTTPJSON(t, store.TaskLeaseRenewalInput{OperationID: "proof-renewal-test", ExpectedLeaseChainDigest: view.LeaseChainDigest, ExpectedChain: taskLeaseHTTPExpected(view), ReplaceTaskIDs: []string{task.ID}})
	call(plain, "POST", renewURL, fresh.Token, renew, 401)
	call(alice, "POST", renewURL, fresh.Token, renew, 403)
	call(bob, "POST", renewURL, fresh.Token, renew, 200)
	call(plain, "POST", renewURL+"/complete-step", fresh.Token, "{}", 401)

	// Even on a binding that also allows ordinary tokens, signed cnf must
	// be honoured, and a live bound task may never be downgraded.
	in.RequireMTLS = false
	binding, err = f.repo.SaveGatewayWorkload(ctx, f.ws.ID, f.owner.ID, binding.ID, binding.Revision, in, true)
	if err != nil {
		t.Fatal(err)
	}
	signed = assertion("proof-optional", a, 60)
	exchange(plain, signed, 401)
	bound := exchange(alice, signed, 200)
	ordinary := exchange(plain, assertion("ordinary-fresh", "", 120), 200)
	call(noCert, "GET", list, ordinary.Token, "", 200)
	taskIn.CredentialID = bound.Credential.ID
	task, err = f.repo.CreateGatewayTask(ctx, f.ws.ID, f.owner.ID, taskIn)
	if err != nil {
		t.Fatal(err)
	}
	renewURL = origin + base + "/tasks/" + task.ID + "/credential-renewal"
	call(plain, "GET", renewURL, ordinary.Token, "", 403)
	view, err = f.repo.GatewayTaskLeaseView(ctx, f.ws.ID, f.owner.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	renew = gatewayHTTPJSON(t, store.TaskLeaseRenewalInput{OperationID: "optional-proof-renewal", ExpectedLeaseChainDigest: view.LeaseChainDigest, ExpectedChain: taskLeaseHTTPExpected(view), ReplaceTaskIDs: []string{task.ID}})
	call(plain, "POST", renewURL, ordinary.Token, renew, 403)
}
