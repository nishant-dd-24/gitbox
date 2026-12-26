package vstudio

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// Installation is a Visual Studio on this PC.
type Installation struct {
	Program      string // the whole path of devenv.exe
	Major, Minor int    // 17.14 is a 2022, 18 is 2026
}

// Installed are the Visual Studios on this PC, the newest first, from what
// their installer notes. The programs that open .sln files are not asked:
// that may be another one, as the user or some installer chose.
//
// The notes and the program have to be ones that nobody else on this PC can
// change: where there is no Visual Studio, any account could make the folder
// and name a program of its own.
func Installed() []Installation {
	data := os.Getenv("ProgramData")
	if !filepath.IsAbs(data) {
		return nil
	}
	return installed(filepath.Join(data, `Microsoft\VisualStudio\Packages\_Instances`))
}

const (
	maxInstances = 100
	maxState     = 4 << 20
)

func installed(records string) []Installation {
	all, err := os.ReadDir(records)
	if err != nil || len(all) > maxInstances {
		return nil
	}
	var out []Installation
	for _, e := range all {
		if i, ok := installation(filepath.Join(records, e.Name(), "state.json")); ok {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(a, b Installation) int {
		if a.Major != b.Major {
			return b.Major - a.Major
		}
		return b.Minor - a.Minor
	})
	return out
}

func installation(record string) (i Installation, ok bool) {
	if !onlyOurs(record) {
		return i, false
	}
	f, err := os.Open(record)
	if err != nil {
		return i, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxState+1))
	if err != nil || len(b) > maxState {
		return i, false
	}
	var s struct {
		Path    string `json:"installationPath"`
		Version string `json:"installationVersion"`
	}
	if json.Unmarshal(b, &s) != nil || !filepath.IsAbs(s.Path) || len(filepath.VolumeName(s.Path)) != 2 {
		return i, false
	}
	// Other products of the same installer have no such program.
	i.Program = filepath.Join(s.Path, `Common7\IDE`, Program)
	major, minor, _ := strings.Cut(s.Version, ".")
	minor, _, _ = strings.Cut(minor, ".")
	i.Major, _ = strconv.Atoi(major)
	i.Minor, _ = strconv.Atoi(minor)
	return i, i.Major > 0 && onlyOurs(i.Program)
}

// onlyOurs is whether path is a file that belongs to this user or to Windows,
// and that nobody else may change.
func onlyOurs(path string) bool {
	i, err := fsafe.Stat(path)
	return err == nil && i.Mode().IsRegular() && i.Mine && i.Others&fsafe.Write == 0
}

const (
	// MaxSolutions is the most that Solutions finds: more are no choice.
	MaxSolutions = 20
	maxEntries   = 50000
	maxLevels    = 8 // folders on the way, and the file
)

// notTheirs are folders with other people's code, and those that programs
// fill.
var notTheirs = []string{"NODE_MODULES", "BOWER_COMPONENTS", "PACKAGES", "BIN", "OBJ", "BACKUP"}

// passedBy is whether Solutions does not look into a folder of that name.
func passedBy(name string) bool {
	return strings.HasPrefix(name, ".") || slices.Contains(notTheirs, strings.ToUpper(name))
}

func isSolution(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".sln" || ext == ".slnx"
}

func sortNames(names []string) {
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
}

// SolutionsAmong is what Solutions finds in a folder with these files, given
// with forward slashes.
func SolutionsAmong(files []string) []string {
	levels := make([][]string, maxLevels)
	for _, f := range files {
		way := strings.Split(f, "/")
		dirs, name := way[:len(way)-1], way[len(way)-1]
		if len(way) <= maxLevels && isSolution(name) && !slices.ContainsFunc(dirs, passedBy) {
			levels[len(dirs)] = append(levels[len(dirs)], f)
		}
	}
	var out []string
	for _, here := range levels {
		sortNames(here)
		out = append(out, here...)
	}
	return out[:min(len(out), MaxSolutions)]
}

// Solutions are the solution files in a project's folder, with forward
// slashes, those nearest to the top first.
func Solutions(folder string) []string {
	var out []string
	seen := 0
	// One level after the other, so that a large folder deep down costs
	// nothing that matters.
	level := []string{""}
	for depth := 0; depth < maxLevels && len(level) > 0; depth++ {
		var below, here []string
		for _, dir := range level {
			entries, err := os.ReadDir(filepath.Join(folder, dir))
			if err != nil {
				continue
			}
			for _, e := range entries {
				if seen++; seen > maxEntries {
					return append(out, here...)
				}
				name, path := e.Name(), filepath.Join(dir, e.Name())
				switch {
				case e.IsDir(): // not a link to one
					if !passedBy(name) {
						below = append(below, path)
					}
				case e.Type().IsRegular() && isSolution(name):
					here = append(here, filepath.ToSlash(path))
				}
			}
		}
		sortNames(here)
		if out = append(out, here...); len(out) > MaxSolutions {
			return out[:MaxSolutions]
		}
		level = below
	}
	return out
}

// For is the Visual Studio that opens a solution: the one that saved it last,
// if it is here, as Windows would choose, and the newest otherwise.
func For(solution string, here []Installation) (Installation, bool) {
	if len(here) == 0 {
		return Installation{}, false
	}
	want := madeBy(solution)
	if i := slices.IndexFunc(here, func(i Installation) bool { return i.Major == want }); i >= 0 {
		return here[i], true
	}
	return here[0], true
}

// madeBy is the major version that a solution names, 0 for none.
func madeBy(solution string) int {
	f, err := os.Open(solution)
	if err != nil {
		return 0
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return 0
	}
	for line := range strings.Lines(string(b)) {
		if name, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(name) == "VisualStudioVersion" {
			v, _, _ = strings.Cut(strings.TrimSpace(v), ".")
			n, _ := strconv.Atoi(v)
			return n
		}
	}
	return 0
}
