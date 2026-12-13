package store

import (
	"fmt"
	"slices"
)

// Only the server can populate the bindings. Preserve the original capability
// digests across upgrades without retaining custom agent labels or explanations.
type endpointHeartbeatRecord struct {
	EndpointHeartbeatInput
	Bindings map[string]string `json:"capabilityBindings"`
}

func endpointVersionResult(v string) string {
	switch v {
	case "endpoint-agent-v1", "endpoint-agent-v2":
		return v
	}
	return "other"
}

func endpointCapabilityReason(c EndpointCapability) string {
	switch c.Reason {
	case "", "unsupported_os", "windows_observer_available", "explicit_mediated_operation_only",
		"interactive_change_listener_conditional_clear_not_pre_paste", "explicit_integrated_application_write_only",
		"configuration_controller_only_not_functional_proof":
		return c.Reason
	}
	if c.Supported {
		return "supported"
	}
	return "unavailable"
}

func endpointHeartbeatResult(in EndpointHeartbeatInput) EndpointHeartbeatInput {
	in.AgentVersion = endpointVersionResult(in.AgentVersion)
	in.Capabilities = slices.Clone(in.Capabilities)
	for i, c := range in.Capabilities {
		in.Capabilities[i].Reason = endpointCapabilityReason(c)
	}
	return in
}

func endpointHeartbeatStorage(in EndpointHeartbeatInput) endpointHeartbeatRecord {
	d := EndpointDevice{EndpointHeartbeatInput: in}
	bindings := make(map[string]string, len(in.Capabilities))
	for _, c := range in.Capabilities {
		_, bindings[c.Channel+":"+c.Scope] = endpointCapability(d, c.Channel, c.Scope)
	}
	return endpointHeartbeatRecord{endpointHeartbeatResult(in), bindings}
}

func endpointPolicyResult(p *EndpointPolicy) {
	p.Reason = "endpoint_policy_request"
	p.Capability.Reason = endpointCapabilityReason(p.Capability)
	p.SourceName = operationsSourceLabel(p.SourceID)
	p.Creator = fmt.Sprintf("成员 #%d", p.CreatorID)
	p.AgentVersion = endpointVersionResult(p.AgentVersion)
	if p.DecisionNote != "" {
		p.DecisionNote = p.Status
	}
}
