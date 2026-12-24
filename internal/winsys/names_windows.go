package winsys

import "strings"

// reserved are the names that lead to a device in every folder.
var reserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}

func init() {
	for _, d := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³"} {
		reserved["COM"+d], reserved["LPT"+d] = true, true
	}
}

// NameTrouble says why the name of a file or folder is one that Windows
// would read as something else, or refuse: a device, an alternate stream,
// another folder, or the same name without its last dot or space. It is
// "" for a name that is fine. Windows 11 takes some device names with an
// extension, such as aux.cs, but Git does not.
func NameTrouble(name string) string {
	if name == "" {
		return "is empty"
	}
	if strings.IndexFunc(name, func(r rune) bool { return r < 0x20 || strings.ContainsRune(`<>:"\|?*`, r) }) >= 0 {
		return "has a character that Windows does not allow"
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return "ends with a dot or a space"
	}
	base, _, _ := strings.Cut(name, ".")
	if reserved[strings.ToUpper(strings.TrimRight(base, " "))] {
		return "is the name of a device"
	}
	return ""
}
