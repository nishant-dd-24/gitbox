// Package sandboxfs builds the sandbox's file system view: the generated
// /etc files and, in bwrap.go, the Bubblewrap mount arguments (DESIGN §5).
package sandboxfs

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Names used inside the sandbox.
const (
	UserName = "gitbox"
	HomeDir  = "/home/gitbox"
	Hostname = "gitbox"
)

// EtcFile is one generated file and where it is mounted in the sandbox.
type EtcFile struct {
	Source string // absolute path in the session runtime directory
	Target string // path inside the sandbox
}

// ShellFor returns the login shell to record for the sandbox user: bash if
// the host provides it under /usr, else sh.
func ShellFor(usrRoot string) string {
	if fi, err := os.Stat(filepath.Join(usrRoot, "bin", "bash")); err == nil && fi.Mode().IsRegular() {
		return "/bin/bash"
	}
	return "/bin/sh"
}

// etcContents returns the generated files keyed by name. Nothing here is
// copied from the host: host users, groups and resolver settings stay out
// of the sandbox (SRS §6.2, threat S9).
func etcContents(uid, gid int, shell string) map[string]string {
	return map[string]string{
		"passwd": fmt.Sprintf("root:x:0:0:root:/root:/usr/sbin/nologin\n"+
			"%s:x:%d:%d:Gitbox:%s:%s\n"+
			"nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin\n",
			UserName, uid, gid, HomeDir, shell),
		"group":    fmt.Sprintf("root:x:0:\n%s:x:%d:\nnogroup:x:65534:\n", UserName, gid),
		"hostname": Hostname + "\n",
		"hosts": "127.0.0.1\tlocalhost " + Hostname + "\n" +
			"::1\tlocalhost ip6-localhost ip6-loopback\n",
		// No resolver: the sandbox has only lo and reaches the network
		// solely through the host-side proxy, which resolves names itself.
		"resolv.conf":   "# Gitbox: no DNS inside the sandbox. Network access goes through the proxy.\n",
		"nsswitch.conf": "passwd: files\ngroup: files\nshadow: files\nhosts: files dns\nnetworks: files\nprotocols: files\nservices: files\n",
	}
}

// WriteEtc writes the generated /etc files into dir (created 0700 if
// missing) and returns them sorted by target.
func WriteEtc(dir string, uid, gid int, shell string) ([]EtcFile, error) {
	if uid < 0 || gid < 0 {
		return nil, fmt.Errorf("invalid uid/gid %d/%d", uid, gid)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	var out []EtcFile
	for name, body := range etcContents(uid, gid, shell) {
		p := filepath.Join(dir, name)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o444)
		if err != nil {
			return nil, err
		}
		_, werr := f.WriteString(body)
		cerr := f.Close()
		if werr != nil {
			return nil, werr
		}
		if cerr != nil {
			return nil, cerr
		}
		out = append(out, EtcFile{Source: p, Target: "/etc/" + name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Target < out[j].Target })
	return out, nil
}

// HostEtc lists host /etc entries that are bound read-only when present:
// TLS trust, alternatives symlinks, the loader cache and the time zone.
var HostEtc = []string{
	"/etc/alternatives",
	"/etc/ca-certificates",
	"/etc/ld.so.cache",
	"/etc/localtime",
	"/etc/pki",
	"/etc/ssl",
}
