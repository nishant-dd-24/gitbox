module github.com/nishant-dd-24/gitbox

go 1.26.0

// Go 1.25+ reads the cgroup CPU limit for GOMAXPROCS and keeps its files
// open, which takes the low descriptors a sandbox's first process needs.
// Gitbox keeps Go 1.22's behaviour here (D-065).
godebug (
	containermaxprocs=0
	updatemaxprocs=0
)
