package store

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
)

var (
	nativeEventID   = regexp.MustCompile(`^([0-9]{9,12}\.[0-9]{1,13}|[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}|(event-ref:|shirudo:status:|shirudo:kernel-obs:|pgaudit:|endpoint:|ai-scan:)[a-f0-9]{64}|ai-egress:[a-f0-9]{32})$`)
	nativeEventRule = regexp.MustCompile(`^(rule-ref:[a-f0-9]{64}|wazuh:([0-9]{1,8}|scarlet\.public_export\.v1)|shirudo:(status:(tampered|lsm-off|degraded)|kernel-obs\.(priv|file))|pgaudit:(read|write|function|role|ddl|misc|misc_set)|endpoint:(activity|blocked|incomplete)|dlp:(allowed|blocked|unknown|ai_egress_(allowed|blocked|unknown))|ai-scan:(model_weights|dataset):(embedded_malware|integrity_violation|provenance_violation|known_vulnerability|unsafe_serialization|sensitive_data|poisoning_indicator):[a-f0-9]{64})$`)
	eventServiceRef = regexp.MustCompile(`^(service-ref:|sha256:)[a-f0-9]{64}$`)
	eventRouteRef   = regexp.MustCompile(`^/route-ref/r[a-f0-9]{32}/r[a-f0-9]{32}$`)
	eventDomainRef  = regexp.MustCompile(`^[a-f0-9]{32}\.[a-f0-9]{32}\.invalid$`)
)

// ProjectExternalEvent removes identifiers from a reported event before it goes
// on the wire or reaches storage. Empty key material permits only already
// projected data and native machine identifiers. Field domains keep unrelated
// pseudonyms independent even when they originated from the same input.
func ProjectExternalEvent(input SecurityEventInput, key []byte, scope string, now time.Time) (SecurityEventInput, error) {
	ref := func(kind, value string) string { return eventResultReference(key, scope, kind, value) }
	// Rules and event references are the join keys for clear/replay. Never
	// replace a missing key with an alias shared by unrelated events.
	if input.EventID == "" || input.Rule == "" || len(input.EventID) > 1024 || len(input.Rule) > 1024 || len(input.Service) > 1024 {
		return SecurityEventInput{}, ErrInvalid
	}
	if !nativeEventID.MatchString(input.EventID) {
		input.EventID = "event-ref:" + ref("event", input.EventID)
		if !nativeEventID.MatchString(input.EventID) {
			return SecurityEventInput{}, ErrInvalid
		}
	}
	if !nativeEventRule.MatchString(input.Rule) {
		input.Rule = "rule-ref:" + ref("rule", input.Rule)
		if !nativeEventRule.MatchString(input.Rule) {
			return SecurityEventInput{}, ErrInvalid
		}
	}
	publicExport := input.Rule == "wazuh:scarlet.public_export.v1" && input.Service == "Scarlet Wazuh Export" && input.Method == "GET" && input.Route == "/api/export"
	if !publicExport && input.Service != "" && !eventServiceRef.MatchString(input.Service) {
		input.Service = "service-ref:" + ref("service", input.Service)
		if !eventServiceRef.MatchString(input.Service) {
			return SecurityEventInput{}, ErrInvalid
		}
	}
	if !publicExport && input.Route != "" && !eventRouteRef.MatchString(input.Route) {
		o, err := runtimesecurity.NormalizeObservation(runtimesecurity.Observation{Method: input.Method, Route: input.Route, ObservedAt: input.ObservedAt, Status: 200})
		if err != nil {
			return SecurityEventInput{}, ErrInvalid
		}
		r := ref("route", runtimesecurity.RouteKey(o.Route))
		if r == "" {
			return SecurityEventInput{}, ErrInvalid
		}
		input.Route = "/route-ref/r" + r[:32] + "/r" + r[32:]
	}
	if c := input.DataContext; c != nil {
		if c.Validate() != nil {
			return SecurityEventInput{}, ErrInvalid
		}
		if c.DestinationDomain != "" && !eventDomainRef.MatchString(c.DestinationDomain) {
			d := ref("destination", c.DestinationDomain)
			if d == "" {
				return SecurityEventInput{}, ErrInvalid
			}
			clone := *c
			clone.DestinationDomain = d[:32] + "." + d[32:] + ".invalid"
			input.DataContext = &clone
		}
	}
	if !validSecurityEventAt(&input, now) {
		return SecurityEventInput{}, ErrInvalid
	}
	return input, nil
}

func eventResultReference(key []byte, scope, kind, value string) string {
	if len(key) != 32 || scope == "" || len(scope) > 80 {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("scarlet-operations-v1\x00" + scope + "\x00" + kind + "\x00" + value))
	return hex.EncodeToString(mac.Sum(nil))
}

var (
	publicAdvisoryID = regexp.MustCompile(`^(CVE-[0-9]{4}-[0-9]{4,19}|GHSA-[23456789cfghjmpqrvwx]{4}-[23456789cfghjmpqrvwx]{4}-[23456789cfghjmpqrvwx]{4}|(RHSA|RLSA|ALSA)-[0-9]{4}:[0-9]{3,8}|(DSA|USN)-[0-9]{3,8}-[0-9]{1,3}|advisory-ref:[a-f0-9]{64})$`)
	publicPatchID    = regexp.MustCompile(`^(patch-ref-[a-f0-9]{64}|[Cc][Vv][Ee]-[0-9]{4}-[0-9]{4,19})$`)
)

// ProjectHostReferences preserves public advisory numbers while replacing local
// patch names and vendor-specific identifiers with stable source references.
func ProjectHostReferences(advisory, patch string, key []byte, scope string) (string, string, error) {
	if advisory != "" && !publicAdvisoryID.MatchString(advisory) {
		ref := eventResultReference(key, scope, "host-advisory", advisory)
		if ref == "" {
			return "", "", ErrInvalid
		}
		advisory = "advisory-ref:" + ref
	}
	if patch != "" && !publicPatchID.MatchString(patch) {
		ref := eventResultReference(key, scope, "host-patch", patch)
		if ref == "" {
			return "", "", ErrInvalid
		}
		patch = "patch-ref-" + ref
	}
	return advisory, patch, nil
}

// EventCredentialKey derives a purpose-specific fallback from the issued source
// secret. Both ends can recognize replays without storing a separate key.
func EventCredentialKey(token string) []byte {
	if !runtimesecurity.ValidSourceToken(token) {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("scarlet:operations:projection-key:v1"))
	return mac.Sum(nil)
}
