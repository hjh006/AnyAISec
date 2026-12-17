// Package aialert is the narrow outbound contract shared by the platform and
// the customer-side alert relay. No customer names, URLs or credential IDs.
package aialert

import (
	"fmt"
	"regexp"
	"slices"
	"time"
)

const Path = "/api/v1/ai-alerts"
const Type = "cn.scarletplume.defense.case.v1"
const MediaType = "application/cloudevents-batch+json"
const Spec = "1.0"
const Prefix = "spa_"

type AlertVersion struct {
	CaseID   int64 `json:"caseId"`
	Revision int64 `json:"revision"`
}
type AlertSnapshot struct {
	AlertVersion
	Lane           string    `json:"lane"`
	Origin         string    `json:"origin"`
	Operation      string    `json:"operation"`
	Signal         string    `json:"signal"`
	Priority       int       `json:"priority"`
	State          string    `json:"state"`
	Hits           int64     `json:"hits"`
	Blocked        int64     `json:"blocked"`
	ReportedDenied int64     `json:"reportedDenied"`
	LastSeen       time.Time `json:"lastSeen"`
}
type AlertCloudEvent struct {
	SpecVersion     string        `json:"specversion"`
	ID              string        `json:"id"`
	Type            string        `json:"type"`
	Source          string        `json:"source"`
	Time            time.Time     `json:"time"`
	DataContentType string        `json:"datacontenttype"`
	Data            AlertSnapshot `json:"data"`
}

var workspace = regexp.MustCompile(`^urn:scarletplume:workspace:[1-9][0-9]{0,18}$`)
var label = regexp.MustCompile(`^[a-z][a-z0-9_]{0,79}$`)

func (ev AlertCloudEvent) Valid() bool {
	d := ev.Data
	return ev.SpecVersion == Spec && ev.Type == Type && ev.DataContentType == "application/json" &&
		workspace.MatchString(ev.Source) && !ev.Time.IsZero() && !d.LastSeen.IsZero() && d.CaseID > 0 && d.Revision > 0 &&
		ev.ID == fmt.Sprintf("%d.%d", d.CaseID, d.Revision) && d.Priority >= 1 && d.Priority <= 3 && d.Hits > 0 &&
		d.Blocked >= 0 && d.ReportedDenied >= 0 && d.Blocked <= d.Hits && d.ReportedDenied <= d.Hits-d.Blocked &&
		slices.Contains([]string{"open", "acknowledged", "resolved"}, d.State) && slices.Contains([]string{"ai", "data", "coverage"}, d.Lane) &&
		label.MatchString(d.Origin) && label.MatchString(d.Operation) && label.MatchString(d.Signal)
}
