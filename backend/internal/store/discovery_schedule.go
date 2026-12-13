package store

import (
	"regexp"
	"time"
	_ "time/tzdata" // The customer may choose any IANA zone, including in a minimal container.
)

const DefaultDiscoveryMinutes = 15

// A window restricts the start of a collection (including an explicit test).
// The end is exclusive. An omitted window allows starts throughout the day.
type DiscoveryWindow struct {
	TimeZone string `json:"timeZone"`
	Start    string `json:"start"`
	End      string `json:"end"`
}

type DiscoverySchedule struct {
	Window      *DiscoveryWindow `json:"window,omitempty"`
	Retry       string           `json:"retry"`
	RuleChanges string           `json:"ruleChanges"`
	FileScan    string           `json:"fileScan"`
	FileBatches string           `json:"fileBatches"`
}

type DiscoveryPlan struct {
	IntervalMinutes          int               `json:"intervalMinutes"`
	Schedule                 DiscoverySchedule `json:"schedule"`
	Starts                   []time.Time       `json:"starts"`
	FirstRetryAt             time.Time         `json:"firstRetryAt"`
	FreshnessMinutes         int               `json:"freshnessMinutes"`
	WindowMayExceedFreshness bool              `json:"windowMayExceedFreshness"`
}

type discoveryCalendar struct {
	zone       *time.Location
	start, end int
}

var discoveryZone = regexp.MustCompile(`^(UTC|[A-Za-z]+(/[A-Za-z0-9_+-]+){1,3})$`)

func discoveryMinute(v string) (int, error) {
	t, err := time.Parse("15:04", v)
	if err != nil || len(v) != 5 {
		return 0, ErrInvalid
	}
	return t.Hour()*60 + t.Minute(), nil
}

func (s *DiscoverySchedule) normalize() (discoveryCalendar, error) {
	if s.Retry == "" {
		s.Retry = "automatic"
	}
	if s.RuleChanges == "" {
		s.RuleChanges = "automatic"
	}
	if s.FileBatches == "" {
		s.FileBatches = "automatic"
	}
	if s.FileScan == "" {
		s.FileScan = "incremental"
	}
	if (s.Retry != "automatic" && s.Retry != "interval") ||
		(s.RuleChanges != "automatic" && s.RuleChanges != "interval") ||
		(s.FileBatches != "automatic" && s.FileBatches != "interval") ||
		(s.FileScan != "incremental" && s.FileScan != "full") {
		return discoveryCalendar{}, ErrInvalid
	}
	w := s.Window
	if w == nil {
		return discoveryCalendar{}, nil
	}
	if len(w.TimeZone) > 64 || !discoveryZone.MatchString(w.TimeZone) {
		return discoveryCalendar{}, ErrInvalid
	}
	start, e := discoveryMinute(w.Start)
	if e != nil {
		return discoveryCalendar{}, e
	}
	end, e := discoveryMinute(w.End)
	if e != nil || start == end {
		return discoveryCalendar{}, ErrInvalid
	}
	zone, e := time.LoadLocation(w.TimeZone)
	if e != nil {
		return discoveryCalendar{}, ErrInvalid
	}
	return discoveryCalendar{zone, start, end}, nil
}

// Advance in real time across zone transitions. Constructing a local time with
// time.Date can silently move a nonexistent spring hour outside the window.
func (c discoveryCalendar) next(t time.Time) time.Time {
	t = t.UTC()
	if c.zone == nil {
		return t
	}
	for {
		local := t.In(c.zone)
		m := local.Hour()*60 + local.Minute()
		if (c.start < c.end && m >= c.start && m < c.end) ||
			(c.start > c.end && (m >= c.start || m < c.end)) {
			return t
		}
		minutes := (c.start - m + 1440) % 1440
		candidate := t.Add(time.Duration(minutes)*time.Minute -
			time.Duration(local.Second())*time.Second - time.Duration(local.Nanosecond()))
		if _, change := local.ZoneBounds(); !change.IsZero() && change.After(t) && change.Before(candidate) {
			candidate = change.UTC()
		}
		t = candidate
	}
}

// Failures get at most three early retries. For a persistently unavailable
// source even a one-minute schedule backs off. The normal period is restored
// on success. A manual test does not participate in this state.
func (s DiscoverySchedule) delay(minutes, failures int, source int64) time.Duration {
	period := time.Duration(minutes) * time.Minute
	if failures <= 0 || s.Retry == "interval" {
		return period
	}
	d := time.Minute << min(failures-1, 6)
	if failures <= 3 {
		return min(period, d+time.Duration(source%16)*time.Second)
	}
	return max(period, min(d, time.Hour))
}

// PreviewDiscoverySchedule is pure. The estimates assume successful, immediate
// completions; the authoritative next start follows each receipt.
func PreviewDiscoverySchedule(now time.Time, minutes int, s DiscoverySchedule) (DiscoveryPlan, error) {
	if minutes < 1 || minutes > 1440 {
		return DiscoveryPlan{}, ErrInvalid
	}
	c, e := s.normalize()
	if e != nil {
		return DiscoveryPlan{}, e
	}
	p := DiscoveryPlan{IntervalMinutes: minutes, Schedule: s, FreshnessMinutes: max(60, 3*minutes)}
	t := c.next(now)
	p.FirstRetryAt = c.next(t.Add(s.delay(minutes, 1, 0)))
	for range 5 {
		p.Starts = append(p.Starts, t)
		t = c.next(t.Add(time.Duration(minutes) * time.Minute))
	}
	if c.zone != nil {
		gap := (c.start - c.end + 1440) % 1440
		p.WindowMayExceedFreshness = gap+minutes >= p.FreshnessMinutes
	}
	return p, nil
}
