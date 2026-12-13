// Package cryptoevidence instruments an explicitly authorized customer crypto
// call. It neither decrypts arbitrary data nor exports input/output/key bytes.
package cryptoevidence

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/hjh006/scarlet-plume/backend/internal/telemetryref"
	"github.com/hjh006/scarlet-plume/backend/internal/valuefingerprint"
	"regexp"
	"strings"
	"time"
)

const ReferenceVersion = "customer_hmac_v1"

type Record struct {
	ReferenceVersion string                 `json:"referenceVersion,omitempty"`
	EventID          string                 `json:"eventId"`
	TraceRef         string                 `json:"traceRef"`
	SpanRef          string                 `json:"spanRef"`
	ObservedAt       time.Time              `json:"observedAt"`
	Operation        string                 `json:"operation"`
	Algorithm        string                 `json:"algorithm"`
	Input            valuefingerprint.Token `json:"input"`
	Output           valuefingerprint.Token `json:"output"`
}
type Recorder struct {
	// TracePrivacyKey is the same customer-only key used by the telemetry collector.
	TracePrivacyKey []byte
	KeyHex          string
	KeyID           string
	Scope           string
}

var traceID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var spanID = regexp.MustCompile(`^[a-f0-9]{16}$`)
var algorithmID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func Valid(r Record) bool {
	if r.ReferenceVersion != ReferenceVersion || r.Algorithm != AlgorithmClass(r.Algorithm) || !traceID.MatchString(r.EventID) || !traceID.MatchString(r.TraceRef) || r.TraceRef == strings.Repeat("0", 32) || !spanID.MatchString(r.SpanRef) || r.SpanRef == strings.Repeat("0", 16) || !algorithmID.MatchString(r.Algorithm) || !valuefingerprint.Valid(r.Input) || !valuefingerprint.Valid(r.Output) || r.Input.KeyID != r.Output.KeyID || r.Input.Scope != r.Output.Scope || r.ObservedAt.IsZero() {
		return false
	}
	return r.Operation == "encrypt" && r.Input.Version == valuefingerprint.Version && r.Output.Version == valuefingerprint.BinaryVersion || r.Operation == "decrypt" && r.Input.Version == valuefingerprint.BinaryVersion && r.Output.Version == valuefingerprint.Version
}

// AlgorithmClass reports the configured algorithm family without disclosing
// customer-supplied provider labels or key names.
func AlgorithmClass(name string) string {
	switch strings.ToUpper(name) {
	case "AES-GCM", "AES-128-GCM", "AES-192-GCM", "AES-256-GCM", "AES-CBC", "AES-CTR", "CHACHA20-POLY1305", "XCHACHA20-POLY1305", "RSA-OAEP", "SM4", "SM4-GCM":
		return strings.ToUpper(name)
	default:
		return "other"
	}
}

// Transform wraps the application's real encryption/decryption function. The
// application retains the returned bytes; only Record is submitted as evidence.
func (r Recorder) Transform(trace, span, operation, algorithm string, input []byte, apply func([]byte) ([]byte, error)) ([]byte, Record, error) {
	if len(r.TracePrivacyKey) < 32 {
		return nil, Record{}, errors.New("configure the customer telemetry privacy key before recording evidence")
	}
	if !traceID.MatchString(trace) || trace == strings.Repeat("0", 32) || !spanID.MatchString(span) || span == strings.Repeat("0", 16) || !algorithmID.MatchString(algorithm) {
		return nil, Record{}, errors.New("invalid trace or transform metadata")
	}
	if apply == nil {
		return nil, Record{}, errors.New("crypto function required")
	}
	var before valuefingerprint.Token
	var e error
	switch operation {
	case "encrypt":
		before, e = valuefingerprint.Create(r.KeyHex, r.KeyID, r.Scope, string(input))
	case "decrypt":
		before, e = valuefingerprint.CreateBytes(r.KeyHex, r.KeyID, r.Scope, input)
	default:
		return nil, Record{}, errors.New("unsupported transform operation")
	}
	if e != nil {
		return nil, Record{}, errors.New("invalid local fingerprint configuration or bounded input")
	}
	output, e := apply(input)
	if e != nil {
		return nil, Record{}, errors.New("customer crypto operation failed")
	}
	var after valuefingerprint.Token
	if operation == "encrypt" {
		after, e = valuefingerprint.CreateBytes(r.KeyHex, r.KeyID, r.Scope, output)
	} else {
		after, e = valuefingerprint.Create(r.KeyHex, r.KeyID, r.Scope, string(output))
	}
	if e != nil {
		return output, Record{}, errors.New("crypto output outside evidence scope")
	}
	id := make([]byte, 16)
	if _, e = rand.Read(id); e != nil {
		return output, Record{}, errors.New("evidence identity unavailable")
	}
	record := Record{EventID: hex.EncodeToString(id), ReferenceVersion: ReferenceVersion, TraceRef: telemetryref.Alias(r.TracePrivacyKey, "trace", trace, 16), SpanRef: telemetryref.Alias(r.TracePrivacyKey, "span", span, 8), ObservedAt: time.Now().UTC(), Operation: operation, Algorithm: AlgorithmClass(algorithm), Input: before, Output: after}
	if !Valid(record) {
		return output, Record{}, errors.New("invalid trace or transform metadata")
	}
	return output, record, nil
}
