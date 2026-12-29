// Package runtimesecurity projects and validates customer-side runtime observations and contracts.
package runtimesecurity

// GatewayContractResult is an offline projection of one complete customer contract.
type GatewayContractResult struct {
	Review     *ContractScan              `json:"review,omitempty"`
	KeyRef     string                     `json:"keyRef"`
	Complete   bool                       `json:"complete"`
	Operations []GatewayContractOperation `json:"operations"`
}
type GatewayContractOperation struct {
	Method     string `json:"method"`
	RouteRef   string `json:"routeRef"`
	Deprecated bool   `json:"deprecated"`
}

const ContractEngine = "openapi-review-v1"

// ContractScan maps METHOD:customer-route-ref to local operation digests.
// The projector omits field names, URLs, samples, versions and source schemas.
type ContractScan struct {
	Engine     string                   `json:"engine"`
	VersionRef string                   `json:"versionRef"`
	Digest     string                   `json:"digest"`
	Operations map[string]OperationScan `json:"operations"`
}

type OperationScan struct {
	Digest    string   `json:"digest"`
	Auth      string   `json:"auth"`
	Sensitive int      `json:"sensitive"`
	Rules     []string `json:"rules"`
}
