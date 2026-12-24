package gitstate

import "io/fs"

// os.Root follows no link out of its folder, and opening waits for nobody.
const openFlags = 0

// inode: the information Go has of a file does not hold its number; its
// size and time have to do.
func inode(fs.FileInfo) uint64 { return 0 }
