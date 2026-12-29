package componentinventory

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
)

var errInvalid = errors.New("invalid component inventory, trust material, assessment or dependency reference")

type localInput struct {
	Subject        Subject         `json:"subject"`
	ObservedDigest string          `json:"observedDigest"`
	ObservedAt     time.Time       `json:"observedAt"`
	Coverage       string          `json:"coverage"`
	BOM            json.RawMessage `json:"bom"`
}
type localComponent struct {
	ID         string            `json:"bom-ref"`
	Type       string            `json:"type"`
	Group      string            `json:"group"`
	Name       string            `json:"name"`
	Version    string            `json:"version"`
	Components []json.RawMessage `json:"components"`
	Hashes     []struct {
		Algorithm string `json:"alg"`
		Digest    string `json:"content"`
	} `json:"hashes"`
}
type localBOM struct {
	Format       string           `json:"bomFormat"`
	Spec         string           `json:"specVersion"`
	Components   []localComponent `json:"components"`
	Dependencies []struct {
		Ref       string   `json:"ref"`
		DependsOn []string `json:"dependsOn"`
	} `json:"dependencies"`
	Vulnerabilities []struct {
		ID      string `json:"id"`
		Ratings []struct {
			Severity string `json:"severity"`
		} `json:"ratings"`
		Affects []struct {
			Ref string `json:"ref"`
		} `json:"affects"`
	} `json:"vulnerabilities"`
}

func localText(s string) bool {
	return len(s) > 0 && len(s) <= 1024 && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, unicode.IsControl)
}
func ref(key []byte, values ...string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("scarlet/components/v1\x00"))
	b, _ := json.Marshal(values)
	mac.Write(b)
	return hex.EncodeToString(mac.Sum(nil))
}

// Project accepts a flat, closed CycloneDX JSON component set. Extra local
// metadata is ignored, never copied. Unsupported nested inventories and
// unresolvable edges fail the whole projection instead of reducing counts.
func Project(r io.Reader, key, seed []byte) (Inventory, error) {
	var input localInput
	var bom localBOM
	const limit = 8 << 20
	raw, e := io.ReadAll(io.LimitReader(r, limit+1))
	if e != nil || len(raw) > limit || len(key) != 32 || len(seed) != ed25519.SeedSize || hmac.Equal(key, seed) ||
		jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || jsonv2.Unmarshal(input.BOM, &bom) != nil ||
		bom.Format != "CycloneDX" || !slices.Contains([]string{"1.4", "1.5", "1.6"}, bom.Spec) || len(bom.Components) == 0 || len(bom.Components) > MaxComponents ||
		input.Coverage == "reviewed" && bom.Vulnerabilities == nil || input.Coverage == "inventory_only" && len(bom.Vulnerabilities) > 0 {
		return Inventory{}, errInvalid
	}
	i := Inventory{Version: Version, Subject: input.Subject, KeyRef: ref(key, "key-id"), Coverage: input.Coverage, ObservedAt: input.ObservedAt.UTC().Truncate(time.Microsecond), ObservedDigest: input.ObservedDigest}
	index := map[string]int{}
	for pos, c := range bom.Components {
		if !localText(c.ID) || !localText(c.Name) || !localText(c.Version) || c.Group != "" && !localText(c.Group) || len(c.Components) > 0 || !slices.Contains(componentKinds, c.Type) {
			return Inventory{}, errInvalid
		}
		if _, ok := index[c.ID]; ok {
			return Inventory{}, errInvalid
		}
		index[c.ID] = pos
		family := ref(key, "family", c.Type, c.Group, c.Name)
		item := Component{Kind: c.Type, Family: family, Ref: ref(key, "version", family, c.Version), Severity: "unknown", Dependencies: []string{}}
		if i.Coverage == "reviewed" {
			item.Severity = "none"
		}
		for _, h := range c.Hashes {
			if h.Algorithm == "SHA-256" {
				sum := strings.ToLower(h.Digest)
				if item.Integrity != "" || !validHash.MatchString(sum) {
					return Inventory{}, errInvalid
				}
				item.Integrity = ref(key, "integrity", sum)
			}
		}
		i.Components = append(i.Components, item)
	}
	seen := map[string]bool{}
	for _, edge := range bom.Dependencies {
		pos, ok := index[edge.Ref]
		if !ok || seen[edge.Ref] {
			return Inventory{}, errInvalid
		}
		seen[edge.Ref] = true
		for _, id := range edge.DependsOn {
			child, ok := index[id]
			if !ok {
				return Inventory{}, errInvalid
			}
			i.Components[pos].Dependencies = append(i.Components[pos].Dependencies, i.Components[child].Ref)
		}
		slices.Sort(i.Components[pos].Dependencies)
	}
	affected := map[string]bool{}
	for _, v := range bom.Vulnerabilities {
		if !localText(v.ID) || len(v.Affects) == 0 {
			return Inventory{}, errInvalid
		}
		worst := 1
		for _, r := range v.Ratings {
			rank := slices.Index(levels, r.Severity)
			if rank < 0 {
				return Inventory{}, errInvalid
			}
			worst = max(worst, rank)
		}
		for _, a := range v.Affects {
			target, ok := index[a.Ref]
			k := v.ID + "\x00" + a.Ref
			if !ok || affected[k] {
				return Inventory{}, errInvalid
			}
			affected[k] = true
			item := &i.Components[target]
			item.Findings++
			if worst > slices.Index(levels, item.Severity) {
				item.Severity = levels[worst]
			}
		}
	}
	slices.SortFunc(i.Components, func(a, b Component) int { return strings.Compare(a.Ref, b.Ref) })
	if !i.Valid() {
		return Inventory{}, errInvalid
	}
	i.Signature = hex.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(seed), i.message()))
	return i, nil
}
