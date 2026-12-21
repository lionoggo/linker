package core

// HelperProtocolVersion identifies the privileged core RPC contract.
// Bump it for incompatible wire changes, not for UI or application releases.
// Generation 2 guarantees DNS recovery before stopping its provider, including
// removal of an orphaned original resolver that points at that same provider.
const HelperProtocolVersion = 2
