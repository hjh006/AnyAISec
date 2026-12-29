package workloadidentity

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkloadConfirmationIsCanonicalAndNeverDowngraded(t *testing.T) {
	policy, sign := signedFixture(t, "EdDSA")
	v, err := New(policy)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	header := `{"alg":"EdDSA","kid":"signing-key-1","typ":"JWT"}`
	valid := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	body := strings.TrimSuffix(rawJSON(claimsFixture(policy, now)), "}")
	with := func(extra string) (Proof, error) {
		return v.Verify(sign(header, body+","+extra+"}"), now)
	}
	good := `"cnf":{"x5t#S256":"` + valid + `"}`
	if proof, err := with(good); err != nil || proof.ClientThumbprint != valid {
		t.Fatal("valid certificate confirmation rejected")
	}
	for _, extra := range []string{
		`"cnf":null`, `"cnf":{}`, `"cnf":{"jkt":"unsupported"}`, `"cnf":{"x5t#S256":null}`,
		`"cnf":{"x5t#S256":"short"}`, `"cnf":{"x5t#S256":"` + valid + `="}`,
		`"cnf":{"x5t#S256":"` + valid + `","extra":"key"}`,
		`"cnf":{"x5t#S256":"` + valid + `","x5t#S256":"` + valid + `"}`,
		good + "," + good, strings.Replace(good, "cnf", "CNF", 1), strings.Replace(good, "S256", "s256", 1),
	} {
		if _, err := with(extra); err == nil {
			t.Fatalf("accepted unsupported confirmation %s", extra)
		}
	}
}

func TestWorkloadPossessionRequiresCurrentVerifiedChain(t *testing.T) {
	now := time.Now()
	token := "sgw_" + strings.Repeat("a", 64)
	hash := sha256.Sum256([]byte(token))
	leaf := &x509.Certificate{Raw: []byte("test-leaf"), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	parent := &x509.Certificate{Raw: []byte("test-parent"), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	state := &tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf, parent}}}
	if CredentialDigest(token, nil) != hex.EncodeToString(hash[:]) || CredentialDigest(token, state) != CredentialDigest(token, nil) {
		t.Fatal("ordinary bearer lookup changed")
	}
	bound := token + BoundSuffix
	thumbprint := ClientThumbprint(state)
	actual := CredentialDigest(bound, state)
	if len(thumbprint) != 43 || len(actual) != 64 || actual == CredentialDigest(token, state) || CredentialDigest(bound, nil) != "" {
		t.Fatal("token binding not enforced")
	}
	if CredentialDigest("scarlet/workload/mtls/v1\x00"+bound+"\x00"+thumbprint, nil) != "" {
		t.Fatal("non-token accepted as lookup key")
	}
	for _, invalid := range []*tls.ConnectionState{
		nil, {}, {HandshakeComplete: true, PeerCertificates: state.PeerCertificates},
		{HandshakeComplete: true, PeerCertificates: state.PeerCertificates, VerifiedChains: [][]*x509.Certificate{{parent}}},
		{PeerCertificates: state.PeerCertificates, VerifiedChains: state.VerifiedChains},
	} {
		if CredentialDigest(bound, invalid) != "" {
			t.Fatal("unverified channel accepted")
		}
	}
	parent.NotAfter = now.Add(-time.Second)
	if CredentialDigest(bound, state) != "" {
		t.Fatal("expired persistent connection accepted")
	}
	path := filepath.Join(t.TempDir(), "client-ca")
	if _, err := ClientTLS(path); err == nil {
		t.Fatal("missing client CA accepted")
	}
	if err := os.WriteFile(path, []byte("not a certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ClientTLS(path); err == nil {
		t.Fatal("invalid client CA accepted")
	}
}
