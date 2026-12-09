package files

import (
	"fmt"
	"path"
	"strings"
)

// CleanPath normalises a user supplied path to an absolute, clean,
// slash-separated path. It rejects empty paths, NUL bytes and ".."
// segments that would climb above the root (instead of silently clamping
// them, which would hide mistakes or attacks). Backslashes are kept as
// ordinary name characters.
func CleanPath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty", ErrInvalidPath)
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: contains NUL", ErrInvalidPath)
	}
	depth := 0
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "", ".":
		case "..":
			depth--
			if depth < 0 {
				return "", fmt.Errorf("%w: %q escapes the root", ErrInvalidPath, p)
			}
		default:
			depth++
		}
	}
	return path.Clean("/" + p), nil
}

// validName checks a single path element such as an upload file name.
func validName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return fmt.Errorf("%w: bad file name %q", ErrInvalidPath, name)
	}
	return nil
}

// ancestors returns the directories between the root and p, excluding
// both: "/a/b/c" -> ["/a", "/a/b"].
func ancestors(p string) []string {
	var out []string
	for d := path.Dir(p); d != "/"; d = path.Dir(d) {
		out = append([]string{d}, out...)
	}
	return out
}
