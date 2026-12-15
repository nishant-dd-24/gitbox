package verify

import (
	"fmt"
	"os"
	"strings"
)

// Finding is one check result.
type Finding struct {
	Check  string
	OK     bool
	Detail string
}

// Findings is a list of results.
type Findings []Finding

// Failed returns the failing findings.
func (fs Findings) Failed() Findings {
	var out Findings
	for _, f := range fs {
		if !f.OK {
			out = append(out, f)
		}
	}
	return out
}

// Err returns an error listing every failure, or nil.
func (fs Findings) Err() error {
	bad := fs.Failed()
	if len(bad) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("security verification failed:")
	for _, f := range bad {
		fmt.Fprintf(&b, "\n  %s: %s", f.Check, f.Detail)
	}
	return fmt.Errorf("%s", b.String())
}

func ok(check, detail string) Finding  { return Finding{check, true, detail} }
func bad(check, detail string) Finding { return Finding{check, false, detail} }

// HostNamespaces reads the caller's namespace links.
func HostNamespaces() (map[string]string, error) {
	out := map[string]string{}
	for _, ns := range NamespaceKinds {
		l, err := os.Readlink("/proc/self/ns/" + ns)
		if err != nil {
			return nil, err
		}
		out[ns] = l
	}
	return out, nil
}

// CheckNamespaces requires every namespace in want to differ from the host.
func CheckNamespaces(r *Report, host map[string]string, want []string) Findings {
	var out Findings
	for _, ns := range want {
		in, h := r.Namespaces[ns], host[ns]
		switch {
		case in == "" || h == "":
			out = append(out, bad("ns-"+ns, "namespace could not be read"))
		case in == h:
			out = append(out, bad("ns-"+ns, "sandbox shares the host "+ns+" namespace "+h))
		default:
			out = append(out, ok("ns-"+ns, in+" != host "+h))
		}
	}
	return out
}

// CheckPrivileges requires empty capability sets and no_new_privs.
func CheckPrivileges(r *Report) Findings {
	var out Findings
	for _, k := range []string{"CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb"} {
		v, present := r.Status[k]
		if !present {
			out = append(out, bad("caps-"+k, "not reported"))
		} else if strings.Trim(v, "0") != "" {
			out = append(out, bad("caps-"+k, "capability set not empty: "+v))
		} else {
			out = append(out, ok("caps-"+k, "empty"))
		}
	}
	if r.Status["NoNewPrivs"] == "1" {
		out = append(out, ok("no-new-privs", "set"))
	} else {
		out = append(out, bad("no-new-privs", "NoNewPrivs="+r.Status["NoNewPrivs"]))
	}
	if r.UID == 0 {
		out = append(out, bad("uid", "sandbox runs as uid 0"))
	} else {
		out = append(out, ok("uid", fmt.Sprintf("uid %d", r.UID)))
	}
	return out
}

// CheckNestedUserNS requires nested user namespaces to be blocked.
func CheckNestedUserNS(r *Report) Finding {
	if strings.HasPrefix(r.NestedUser, "blocked") {
		return ok("nested-userns", r.NestedUser)
	}
	return bad("nested-userns", "nested user namespace creation "+r.NestedUser)
}

// CheckNetwork requires loopback to be the only interface.
func CheckNetwork(r *Report) Finding {
	if len(r.Interfaces) == 1 && r.Interfaces[0] == "lo" {
		return ok("net-interfaces", "only lo")
	}
	return bad("net-interfaces", "interfaces present: "+strings.Join(r.Interfaces, ","))
}

// CheckPids requires the sandbox to see at most max processes.
func CheckPids(r *Report, max int) Finding {
	if len(r.Pids) == 0 {
		return bad("pid-visibility", "no processes visible: /proc not mounted?")
	}
	if len(r.Pids) > max {
		return bad("pid-visibility", fmt.Sprintf("%d processes visible (max %d): host PID namespace?", len(r.Pids), max))
	}
	return ok("pid-visibility", fmt.Sprintf("%d processes visible", len(r.Pids)))
}

// CheckTmpfsSize requires each path's size to be at most limit bytes.
func CheckTmpfsSize(r *Report, limits map[string]uint64) Findings {
	var out Findings
	for p, lim := range limits {
		got, present := r.TmpfsSizes[p]
		switch {
		case !present:
			out = append(out, bad("tmpfs-size "+p, "not measured"))
		case got == 0 || got > lim:
			out = append(out, bad("tmpfs-size "+p, fmt.Sprintf("size %d exceeds limit %d", got, lim)))
		default:
			out = append(out, ok("tmpfs-size "+p, fmt.Sprintf("%d bytes", got)))
		}
	}
	return out
}

// CheckCollectErrors fails if Collect could not read something.
func CheckCollectErrors(r *Report) Finding {
	if len(r.Errors) > 0 {
		return bad("collect", strings.Join(r.Errors, "; "))
	}
	return ok("collect", "all state readable")
}
