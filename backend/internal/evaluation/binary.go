// Package evaluation compares bounded, reviewed samples without treating
// missing evidence as either a successful detection or a correct rejection.
package evaluation

// BinaryScore keeps unverified or truncated samples out of true negatives.
type BinaryScore struct {
	TP         int      `json:"tp"`
	FP         int      `json:"fp"`
	TN         int      `json:"tn"`
	FN         int      `json:"fn"`
	Unverified int      `json:"unverified"`
	Limited    int      `json:"limited"`
	Scored     int      `json:"scored"`
	Precision  *float64 `json:"precision"`
	Recall     *float64 `json:"recall"`
}

func (s *BinaryScore) Record(expected, hit, verified, limited bool) {
	if limited {
		s.Limited++
	}
	if !verified || limited {
		s.Unverified++
		return
	}
	s.Scored++
	switch {
	case expected && hit:
		s.TP++
	case !expected && hit:
		s.FP++
	case expected:
		s.FN++
	default:
		s.TN++
	}
	s.refresh()
}

func (s *BinaryScore) refresh() {
	ratio := func(n, d int) *float64 {
		if d == 0 {
			return nil
		}
		v := float64(n) / float64(d)
		return &v
	}
	s.Precision = ratio(s.TP, s.TP+s.FP)
	s.Recall = ratio(s.TP, s.TP+s.FN)
}
