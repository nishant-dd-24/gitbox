// Package fdguard keeps handles that Gitbox inherited from its parent
// away from the programs it starts.
package fdguard

// CloseOnExecAbove has nothing to do on Windows: a child gets only the
// handles that are listed for it, and Go lists none but the standard ones
// and those asked for by name. The standard handles must be set for every
// child, or it gets its parent's (WINDOWS.md F-W16).
func CloseOnExecAbove(int) error { return nil }
