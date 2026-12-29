package workloadidentity

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

// ClientTLS accepts ordinary clients too. A certificate-bound assertion or token
// requires a verified chain on the actual incoming connection at each use.
func ClientTLS(caFile string) (*tls.Config, error) {
	file, err := os.Open(caFile)
	if err != nil {
		return nil, errors.New("workload client CA file unavailable")
	}
	defer file.Close()
	pem, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	roots := x509.NewCertPool()
	if err != nil || len(pem) > 1<<20 || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid workload client CA bundle")
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, ClientCAs: roots, ClientAuth: tls.VerifyClientCertIfGiven}, nil
}

// ClientThumbprint returns the RFC 8705 x5t#S256 value. Recheck expiry on
// each request because an HTTP keep-alive can outlive the certificate.
// Never derive this value from a forwarding header.
func ClientThumbprint(state *tls.ConnectionState) string {
	if state == nil || !state.HandshakeComplete || len(state.PeerCertificates) == 0 {
		return ""
	}
	now := time.Now()
	leaf := state.PeerCertificates[0]
	for _, chain := range state.VerifiedChains {
		if len(chain) == 0 || !leaf.Equal(chain[0]) {
			continue
		}
		valid := true
		for _, cert := range chain {
			if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
				valid = false
				break
			}
		}
		if valid {
			digest := sha256.Sum256(leaf.Raw)
			return base64.RawURLEncoding.EncodeToString(digest[:])
		}
	}
	return ""
}

const BoundSuffix = ".mtls"

// CredentialDigest keeps ordinary bearer hashes compatible. For an opaque
// certificate-bound token, the authenticated gateway looks it up using the
// verified leaf thumbprint too. Removing the suffix cannot match this digest.
// Neither the certificate nor its fingerprint needs to leave the gateway.
func CredentialDigest(token string, state *tls.ConnectionState) string {
	if strings.ContainsRune(token, '\x00') {
		return ""
	}
	if strings.HasPrefix(token, "sgw_") && strings.HasSuffix(token, BoundSuffix) {
		ref := ClientThumbprint(state)
		if ref == "" || len(token) != 68+len(BoundSuffix) {
			return ""
		}
		token = "scarlet/workload/mtls/v1\x00" + token + "\x00" + ref
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
