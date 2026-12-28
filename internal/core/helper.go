package core

// HelperProtocolVersion identifies the privileged core RPC contract.
// Bump it for incompatible wire changes, not for UI or application releases.
// Generation 2 guarantees DNS recovery before stopping its provider, including
// removal of an orphaned original resolver that points at that same provider.
const HelperProtocolVersion = 2

// HelperStatus is what one read of the Linker Helper's info says about it.
type HelperStatus struct {
	// Compatible: it speaks this Linker's protocol and runs the same core,
	// so configurations can be started in it.
	Compatible bool
	// Outdated: it is not the Helper this Linker would install, so updating
	// it is offered: another revision (internal/helperrev; a Helper from
	// before revisions reports none), or not Compatible. This is the one
	// meaning of "outdated"; a Linker release that leaves the Helper's code
	// alone does not make it so.
	Outdated bool
	// Revision is the Helper's revision, "" when it does not say.
	Revision string
	// Linker is the release the Helper comes from, "" when it does not say.
	Linker string
	// Features are what the Helper can do (HelperFeatures).
	Features []string
}
