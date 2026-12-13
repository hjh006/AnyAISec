package runtimesecurity

// GatewayContractResult is an offline projection of one complete customer contract.
type GatewayContractResult struct {
	KeyRef     string                     `json:"keyRef"`
	Complete   bool                       `json:"complete"`
	Operations []GatewayContractOperation `json:"operations"`
}
type GatewayContractOperation struct {
	Method     string `json:"method"`
	RouteRef   string `json:"routeRef"`
	Deprecated bool   `json:"deprecated"`
}
