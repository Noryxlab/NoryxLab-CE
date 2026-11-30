//go:build !enterprise

package handlers

// A Community build cannot manage regulated datasets, whatever the
// installation calls them. Creation is refused and any regulated dataset
// already recorded stays hidden, so downgrading an installation cannot
// silently expose regulated data through an edition that has none of the
// controls for it.
//
// Named for the property and not for the first framework we served: the
// levels are the installation's own since ADR-061, and "hds" is one of them
// rather than the name of the idea.
func (h Handlers) regulatedDatasetsAvailable() bool { return false }
