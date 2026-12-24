//go:build !windows

package backend

import (
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// ProbeFindings turns the report of a backend's probe sandbox into
// capability findings. Every backend uses the same rules, so a capability
// means the same thing whichever backend reports it (SRS §12.4).
// tmpfs maps each size-limited tmpfs in the probe to its expected size;
// maxPids is the number of processes the probe itself accounts for;
// rootAs is passed to verify.CheckUID.
func ProbeFindings(rep *verify.Report, host map[string]string, tmpfs map[string]uint64, maxPids, rootAs int) []Finding {
	var out []Finding
	add := func(c profile.Capability, ok bool, detail string) {
		out = append(out, Finding{Capability: c, OK: ok, Detail: detail})
	}
	nsCap := map[string]profile.Capability{
		"user": profile.UserNS, "mnt": profile.MountNS, "pid": profile.PIDNS,
		"net": profile.NetNS, "ipc": profile.IPCNS, "uts": profile.UTSNS,
	}
	ns := map[profile.Capability]Finding{}
	for _, f := range verify.CheckNamespaces(rep, host, []string{"user", "mnt", "pid", "net", "ipc", "uts"}) {
		c := nsCap[strings.TrimPrefix(f.Check, "ns-")]
		ns[c] = Finding{Capability: c, OK: f.OK, Detail: f.Detail}
	}
	// A PID namespace only counts if host processes are invisible, a
	// network namespace only if loopback is the sole interface.
	if f := verify.CheckPids(rep, maxPids); !f.OK {
		ns[profile.PIDNS] = Finding{Capability: profile.PIDNS, Detail: f.Detail}
	}
	if f := verify.CheckNetwork(rep); !f.OK {
		ns[profile.NetNS] = Finding{Capability: profile.NetNS, Detail: f.Detail}
	}
	for _, c := range []profile.Capability{profile.UserNS, profile.MountNS, profile.PIDNS, profile.NetNS, profile.IPCNS, profile.UTSNS} {
		if f, ok := ns[c]; ok {
			out = append(out, f)
		}
	}
	var detail string
	nnp, capsOK := true, true
	for _, f := range verify.CheckPrivileges(rep) {
		switch {
		case f.Check == "no-new-privs":
			nnp = f.OK
		case !f.OK:
			capsOK = false
		}
	}
	add(profile.NoNewPrivs, nnp, "NoNewPrivs="+rep.Status["NoNewPrivs"])
	detail = "CapEff=" + rep.Status["CapEff"] + " CapBnd=" + rep.Status["CapBnd"]
	if u := verify.CheckUID(rep, rootAs); !u.OK {
		capsOK, detail = false, u.Detail
	}
	add(profile.NoCaps, capsOK, detail)
	nf := verify.CheckNestedUserNS(rep)
	add(profile.NoNestedUser, nf.OK, nf.Detail)
	sf := verify.CheckSyscallFilter(rep, sysfilter.Options{})
	add(profile.SysFilter, sf.OK, sf.Detail)
	tf := verify.CheckTmpfsSize(rep, tmpfs)
	detail = "no tmpfs in probe"
	if len(tf) > 0 {
		detail = tf[0].Detail
	}
	add(profile.TmpfsSize, len(tf) > 0 && tf.Err() == nil, detail)
	return out
}

// AddAll records findings in caps.
func (c *Capabilities) AddAll(fs []Finding) {
	if c.Set == nil {
		c.Set = profile.Set{}
	}
	for _, f := range fs {
		c.Findings = append(c.Findings, f)
		if f.OK {
			c.Set[f.Capability] = true
		} else {
			delete(c.Set, f.Capability)
		}
	}
}
