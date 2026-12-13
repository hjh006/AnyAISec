package governanceops

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMarketIndexScopeAndFreshness(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	out, ok := Markets(nil, now)
	if !ok || len(out.Markets) != 249 || out.RefreshRequired {
		t.Fatal("incorrect market list")
	}
	covered, privacy, cyber, eu, withSource := 0, 0, 0, 0, 0
	for i, m := range out.Markets {
		if len(m.Code) != 2 || i > 0 && m.Code <= out.Markets[i-1].Code {
			t.Fatal("invalid or duplicate code")
		}
		if m.PrivacyTracker != "outside_tracker" {
			covered++
		}
		if m.PrivacyTracker == "listed" {
			privacy++
		}
		if m.CybercrimeTracker == "listed" {
			cyber++
		}
		if len(m.Sources) > 0 {
			withSource++
		}
		for _, s := range m.Sources {
			u, e := url.Parse(s.SourceURL)
			if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || s.Title == "" || s.Review == "" || !slices.Contains([]string{"law", "directive", "guidance", "policy"}, s.Kind) {
				t.Fatal("incomplete source", m.Code)
			}
			if s == euAI {
				eu++
			}
		}
	}
	if covered != 195 || privacy != 155 || cyber != 175 || eu != 27 || withSource < 243 {
		t.Fatal(covered, privacy, cyber, eu, withSource)
	}
	for _, group := range []map[string][]MarketSource{mainMarkets, europeMiddleEast, asiaMarkets, americasAfrica, additionalMarketSources, decisionSources, localControlSources, marketDevelopments} {
		for code := range group {
			if !KnownMarket(code) {
				t.Fatal(code)
			}
		}
	}
	t.Logf("jurisdictions with scoped sources: %d", withSource)
	for _, bad := range [][]string{{}, {"CN", "CN"}, {"CN", "us"}, {"XX"}, {"EU"}, {"ZZ"}, {"US "}, {"GB", ""}} {
		if _, ok := Markets(bad, now); ok {
			t.Fatal("invalid selection accepted", bad)
		}
	}
	chosen, ok := Markets([]string{"VA", "DE", "AF", "CN"}, time.Date(2027, 3, 12, 0, 0, 0, 0, time.UTC))
	if !ok || !chosen.RefreshRequired || chosen.Markets[0].Code != "AF" || len(chosen.Markets[0].Sources) != 0 || !strings.Contains(chosen.Markets[2].Sources[0].Title, "欧盟") || chosen.Markets[3].PrivacyTracker != "no_data" {
		t.Fatal("unknown or stale market promoted")
	}
}

func TestMarketReferenceProvenanceAndCopies(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	all, ok := Markets(nil, now)
	if !ok || len(all.DocumentIndexSHA256) != 64 || len(all.TrackerSHA256) != 64 || all.TrackerSHA256 == all.DocumentIndexSHA256 {
		t.Fatal("index versions")
	}
	var indexed, privacy, cyber, profiles, dpa, developments int
	codes := map[string]bool{}
	for _, m := range all.Markets {
		if m.Name == "" || m.Code != "TW" && (len(m.M49) != 3 || codes[m.M49]) {
			t.Fatal("name or M49", m.Code)
		}
		codes[m.M49] = true
		if m.DocumentIndexCovered {
			indexed++
		} else if m.PrivacyDocuments != 0 || m.CybercrimeDocuments != 0 {
			t.Fatal("missing provenance", m.Code)
		}
		privacy += m.PrivacyDocuments
		cyber += m.CybercrimeDocuments
		if m.PolicyNavigatorURL != "" {
			if !strings.HasPrefix(m.PolicyNavigatorURL, all.PolicyNavigatorURL+"/") {
				t.Fatal("profile", m.Code)
			}
			profiles++
		}
		if m.PrivacyAuthorityDirectory != "" {
			if !strings.HasSuffix(m.PrivacyAuthorityDirectory, "#"+strings.ToLower(m.Code)) {
				t.Fatal("directory", m.Code)
			}
			dpa++
		}
		if !slices.Contains([]string{"scoped_instrument", "local_reference", "regional_guidance", "local_sources_required"}, m.SourceLevel) {
			t.Fatal("scope", m.Code)
		}
		for _, src := range m.Developments {
			developments++
			if src.Kind != "consultation" && src.Kind != "proposal" {
				t.Fatal("classified as a proposal", m.Code)
			}
		}
		for _, ref := range append(slices.Clone(m.Developments), m.RegionalGuidance...) {
			u, e := url.Parse(ref.SourceURL)
			if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || ref.Title == "" || ref.Review == "" {
				t.Fatal("reference", m.Code)
			}
		}
	}
	if indexed != 194 || privacy != 226 || cyber != 215 || profiles != 94 || dpa != 30 || developments < 10 {
		t.Fatal(indexed, privacy, cyber, profiles, dpa, developments)
	}
	one, _ := Markets([]string{"DE", "BD"}, now)
	one.Markets[1].RegionalGuidance[0].Title = "modified"
	one.Markets[1].Sources[0].Title = "modified"
	one.Markets[0].Developments[0].Title = "modified"
	next, _ := Markets([]string{"DE", "BD"}, now)
	if next.Markets[1].RegionalGuidance[0].Title == "modified" || next.Markets[1].Sources[0].Title == "modified" || next.Markets[0].Developments[0].Title == "modified" {
		t.Fatal("mutable shared catalog")
	}
}

func TestAutomationReferencesSeparateLawFromReadiness(t *testing.T) {
	all, _ := Markets(nil, time.Now())
	counts := map[string]int{}
	regionals, src, refs, papers := 0, 0, 0, 0
	for _, m := range all.Markets {
		counts[m.SourceLevel]++
		src += len(m.Sources)
		refs += len(m.RegionalGuidance)
		if m.ReadinessReportURL != "" {
			papers++
			if !strings.HasPrefix(m.ReadinessReportURL, "https://www.unesco.org/") {
				t.Fatal("unverified report link")
			}
		}
		if FrenchOverseas(m.Code) {
			regionals++
			if EUMember(m.Code) || !slices.Contains(m.Sources, frPrivacy) || !slices.Contains(m.Sources, frDecision) || slices.Contains(m.Sources, euAI) {
				t.Fatal("invalid territorial mapping", m.Code)
			}
		}
		for _, src := range m.Sources {
			if src.SourceURL == m.ReadinessReportURL {
				t.Fatal("readiness assessment mistaken for a local rule", m.Code)
			}
		}
		switch m.Code {
		case "CU", "KH":
			if m.ReadinessReportURL == "" || m.SourceLevel != "scoped_instrument" {
				t.Fatal("readiness and legal materials must be separate", m.Code)
			}
		case "CF", "DJ":
			if len(m.Developments) > 0 || m.SourceLevel != "scoped_instrument" {
				t.Fatal("superseded proposal still pending", m.Code)
			}
		case "ST":
			if m.ReadinessReportURL == "" || m.SourceLevel != "local_reference" {
				t.Fatal("registration guidance or UNESCO profile mistaken for a law")
			}
		}
	}
	if regionals != 12 || papers != 8 {
		t.Fatal(regionals, papers)
	}
	t.Log("market coverage", counts, "local sources", src, "regional guidance", refs, "readiness", papers)
}
