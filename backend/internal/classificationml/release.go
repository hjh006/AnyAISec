package classificationml

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

const ReleaseAlgorithm = "multinomial-naive-bayes-v1"

// Projection contains counts for the three registered classes and abstentions.
// The platform derives all percentages from those counts.
type Projection struct {
	Algorithm        string  `json:"algorithm"`
	FamilyRef        string  `json:"familyRef"`
	VersionRef       string  `json:"versionRef"`
	EvaluationDigest string  `json:"evaluationDigest"`
	ModelDigest      string  `json:"modelDigest"`
	TrainCount       int     `json:"trainCount"`
	Confusion        [][]int `json:"confusion"`
}
type ReleaseMetrics struct {
	Category  string `json:"category"`
	TP        int    `json:"tp"`
	FP        int    `json:"fp"`
	FN        int    `json:"fn"`
	Abstained int    `json:"abstained"`
}

func IsRef(v string) bool {
	if len(v) != 64 || strings.ToLower(v) != v {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}
func (p Projection) Metrics() ([]ReleaseMetrics, bool) {
	if p.Algorithm != ReleaseAlgorithm || !IsRef(p.FamilyRef) || !IsRef(p.VersionRef) || !IsRef(p.ModelDigest) || !IsRef(p.EvaluationDigest) || p.TrainCount < 6 || p.TrainCount > 498 || len(p.Confusion) != 3 {
		return nil, false
	}
	counts := make([]ReleaseMetrics, 3)
	total := 0
	for i, row := range p.Confusion {
		if len(row) != 4 {
			return nil, false
		}
		counts[i].Category = Categories[i]
		for j, n := range row {
			if n < 0 || n > 500 {
				return nil, false
			}
			total += n
			if i == j {
				counts[i].TP += n
				continue
			}
			counts[i].FN += n
			if j < 3 {
				counts[j].FP += n
			} else {
				counts[i].Abstained = n
			}
		}
	}
	return counts, total >= 2 && total+p.TrainCount <= 500
}
func projectionDigest(key []byte, scope string, data any) string {
	if len(key) != 32 {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("classification-release/" + scope + "/v1\x00"))
	if json.NewEncoder(mac).Encode(data) != nil {
		return ""
	}
	return hex.EncodeToString(mac.Sum(nil))
}
func ModelRef(key []byte, m Model) string { return projectionDigest(key, "model", m) }
func ProjectRelease(key []byte, family, version string, examples []Example, minScore float64) (Projection, Model, error) {
	var p Projection
	if len(key) != 32 || len(family) > 128 || len(version) > 128 || strings.TrimSpace(family) == "" || strings.TrimSpace(version) == "" {
		return p, Model{}, ErrDataset
	}
	m, ev, err := Train(examples, minScore)
	if err != nil {
		return p, Model{}, err
	}
	var evaluation []string
	for _, ex := range examples {
		if ex.Split == "evaluation" {
			evaluation = append(evaluation, projectionDigest(key, "example", ex))
		}
	}
	slices.Sort(evaluation)
	p = Projection{FamilyRef: projectionDigest(key, "family", family), VersionRef: projectionDigest(key, "version", []string{family, version}), ModelDigest: ModelRef(key, m), EvaluationDigest: projectionDigest(key, "evaluation", evaluation), Algorithm: m.Algorithm, TrainCount: m.TrainCount}
	for _, actual := range Categories {
		row := []int{}
		for _, predicted := range []string{"business", "personal", "sensitive_personal", "unknown"} {
			row = append(row, ev.Confusion[actual][predicted])
		}
		p.Confusion = append(p.Confusion, row)
	}
	if _, ok := p.Metrics(); !ok {
		return Projection{}, Model{}, ErrDataset
	}
	return p, m, nil
}
