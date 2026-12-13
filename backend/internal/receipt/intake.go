package receipt

// Positions start at one in the exact published revision, including disabled
// entries. No endpoint, customer alias or credential is needed in a plan.
type AIIntakeRegistration struct {
	PublishedRevision int64             `json:"publishedRevision"`
	Bindings          []AIIntakeBinding `json:"bindings"`
	Apply             bool              `json:"apply,omitempty"`
}

type AIIntakeBinding struct {
	Application int    `json:"application"`
	TokenDigest string `json:"tokenDigest"`
}

type AIIntakeAssignment struct {
	Application int   `json:"application"`
	SourceID    int64 `json:"sourceId,omitempty"`
	Created     bool  `json:"created"`
}

type AIIntakePlan struct {
	PublishedRevision int64                `json:"publishedRevision"`
	NeedsBinding      []int                `json:"needsBinding"`
	Assignments       []AIIntakeAssignment `json:"assignments"`
	RemainingSlots    int                  `json:"remainingSlots"`
}
