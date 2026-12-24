package workspace

import "os"

// removeTree deletes a workspace. os.RemoveAll takes the read-only mark
// off a file it cannot remove, as Git's objects have, and removes a link
// or junction itself, never what it leads to.
func removeTree(p string) error { return os.RemoveAll(p) }
