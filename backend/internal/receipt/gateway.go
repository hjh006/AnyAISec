package receipt

// The controller echoes a fresh challenge with the opaque ID after committing
// the heartbeat or result. Older customer nodes can still omit the challenge.
const GatewayNonceHeader = "X-Scarlet-Receipt-Nonce"
const GatewayBindingHeader = "X-Scarlet-Receipt-For"

func GatewayBinding(nonce, ref string) string { return nonce + "." + ref }
