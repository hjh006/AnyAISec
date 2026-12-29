package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
)

type projection struct {
	key   []byte
	scope string
}

func validLocalID(s string) bool {
	return len(s) > 0 && len(s) <= 256 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validDevice(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}

func localProjection() (projection, error) {
	key, e := hex.DecodeString(os.Getenv("SCARLET_ENDPOINT_KEY_HEX"))
	scope := os.Getenv("SCARLET_ENDPOINT_SCOPE")
	if e != nil || len(key) != 32 || !validLocalID(scope) || len(scope) > 80 {
		return projection{}, invalid
	}
	return projection{key: key, scope: scope}, nil
}

// Device derivation matches endpoint-agent. Keep the shared key at the
// customer projection node. Endpoints require only the pseudonymous handle.
func (p projection) ref(kind, value string) string {
	mac := hmac.New(sha256.New, p.key)
	mac.Write([]byte(p.scope + "\x00" + kind + "\x00" + value))
	return hex.EncodeToString(mac.Sum(nil))
}

type localEvent struct {
	ID       string    `json:"id"`
	Device   string    `json:"deviceId"`
	Severity string    `json:"severity"`
	At       time.Time `json:"observedAt"`
}

func validFormat(source, format string) bool {
	return format == "normalized" || format == "wazuh" && source == "siem" || format == "defender" && (source == "edr" || source == "xdr") || format == "entra" && source == "identity"
}

func (p projection) project(source, format string, raw []byte) (aidrsignal.Report, error) {
	var event localEvent
	var r aidrsignal.Report
	if !validFormat(source, format) {
		return r, invalid
	}
	switch format {
	case "normalized":
		if !decodeJSON(raw, &event, true) {
			return r, invalid
		}
	case "wazuh":
		var v struct {
			ID        string `json:"id"`
			Timestamp string `json:"timestamp"`
			Rule      struct {
				Level int `json:"level"`
			} `json:"rule"`
			Agent struct {
				ID string `json:"id"`
			} `json:"agent"`
		}
		if !decodeJSON(raw, &v, false) || v.Rule.Level < 1 || v.Rule.Level > 15 {
			return r, invalid
		}
		event.ID, event.Device = v.ID, v.Agent.ID
		event.At, _ = time.Parse(time.RFC3339Nano, v.Timestamp)
		if event.At.IsZero() {
			event.At, _ = time.Parse("2006-01-02T15:04:05.999999999-0700", v.Timestamp)
		}
		switch {
		case v.Rule.Level >= 10:
			event.Severity = "high"
		case v.Rule.Level >= 7:
			event.Severity = "medium"
		default:
			event.Severity = "low"
		}
	case "defender":
		// Microsoft Graph security/alerts_v2. Require one unambiguous device.
		var v struct {
			ID       string    `json:"id"`
			Severity string    `json:"severity"`
			Created  time.Time `json:"createdDateTime"`
			Evidence []struct {
				Type  string `json:"@odata.type"`
				Entra string `json:"azureAdDeviceId"`
				MDE   string `json:"mdeDeviceId"`
			} `json:"evidence"`
		}
		if !decodeJSON(raw, &v, false) {
			return r, invalid
		}
		event.ID, event.Severity, event.At = v.ID, v.Severity, v.Created
		for _, item := range v.Evidence {
			if item.Type != "#microsoft.graph.security.deviceEvidence" {
				continue
			}
			d := item.Entra
			if d == "" {
				d = item.MDE
			}
			if d == "" || event.Device != "" && event.Device != d {
				return r, invalid
			}
			event.Device = d
		}
	case "entra":
		var v struct {
			ID      string    `json:"id"`
			Risk    string    `json:"riskLevelDuringSignIn"`
			Created time.Time `json:"createdDateTime"`
			Device  struct {
				ID string `json:"deviceId"`
			} `json:"deviceDetail"`
		}
		if !decodeJSON(raw, &v, false) || v.Risk != "high" && v.Risk != "medium" && v.Risk != "low" {
			return r, invalid
		}
		event.ID, event.Device, event.At, event.Severity = v.ID, v.Device.ID, v.Created, v.Risk
	}
	if !validLocalID(event.ID) || !validLocalID(event.Device) || event.At.IsZero() {
		return r, invalid
	}
	switch event.Severity {
	case "P1", "critical", "high":
		r.Severity = "P1"
	case "P2", "medium":
		r.Severity = "P2"
	case "P3", "low", "informational":
		r.Severity = "P3"
	default:
		return r, invalid
	}
	switch source {
	case "identity":
		r.Kind = "identity_risk"
	case "edr":
		r.Kind = "endpoint_alert"
	case "siem", "xdr":
		r.Kind = "correlated_alert"
	default:
		return r, invalid
	}
	r.Product, r.Source, r.ObservedAt = source, source, event.At.UTC()
	r.EntityRef = p.ref("device", event.Device)
	r.EventRef = p.ref("aidr-"+source, event.ID)
	return r, nil
}
