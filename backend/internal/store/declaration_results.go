package store

import "strings"

// References are verified against the workspace and the field before reuse.
// This keeps an unchanged edit stable without treating arbitrary user text as a reference.
func (k flowResultKey) activityInput(in ActivityInput) ActivityInput {
	in.Name = k.value("activity-name", in.Name, true)
	in.Purpose = k.activityFact("purpose", in.Purpose)
	in.Recipient = k.activityFact("recipient", in.Recipient)
	in.Region = k.activityFact("region", in.Region)
	in.RetentionPolicy = k.activityFact("retention", in.RetentionPolicy)
	in.TransferPath = k.activityFact("transfer", in.TransferPath)
	in.Safeguards = k.activityFact("safeguards", in.Safeguards)
	return in
}

func (k flowResultKey) activityFact(field, value string) string {
	// Preserve the missing-evidence state used by assessmentFacts.
	if value == "unknown" {
		return value
	}
	return k.value("activity-"+field, value, true)
}

func (k flowResultKey) activitySnapshot(a Activity) Activity {
	out := resultActivity(a)
	out.ActivityInput = k.activityInput(a.ActivityInput)
	return out
}

// A two-letter region code is a categorical result. Site-specific region
// descriptions follow the same reference scheme as the other network fields.
func (k flowResultKey) networkRegion(value string) string {
	if regionCodePattern.MatchString(value) {
		return value
	}
	return k.value("network-region", value, true)
}

func (k flowResultKey) networkInput(in SecurityNetworkBindingInput) SecurityNetworkBindingInput {
	in.Site = k.value("network-site", in.Site, true)
	in.Circuit = k.value("network-circuit", in.Circuit, true)
	in.VRF = k.value("network-vrf", in.VRF, true)
	in.ApplicationRef = k.value("network-application", in.ApplicationRef, true)
	in.Region = k.networkRegion(in.Region)
	in.Receiver = k.value("network-receiver", in.Receiver, true)
	in.Purpose = k.value("network-purpose", in.Purpose, true)
	in.EvidenceRef = k.value("network-evidence", in.EvidenceRef, true)
	return in
}

func (k flowResultKey) networkProposal(b SecurityNetworkBinding, in SecurityNetworkChangeInput) SecurityNetworkChange {
	b.SecurityNetworkBindingInput = k.networkInput(b.SecurityNetworkBindingInput)
	b.EvidenceType = "declared"
	in.ProposedApplicationRef = k.value("network-application", in.ProposedApplicationRef, true)
	in.ProposedRegion = k.networkRegion(in.ProposedRegion)
	in.Reason = "网络关联变更申请"
	return networkChangeProposal(b, in)
}

func (b SecurityNetworkBindingInput) matchesResult(query string) bool {
	if query == "" {
		return true
	}
	for _, v := range []string{b.Site, b.Circuit, b.VRF, b.ApplicationRef, b.Region, b.Receiver, b.Purpose, b.EvidenceRef} {
		if strings.Contains(strings.ToLower(v), query) {
			return true
		}
	}
	return false
}
