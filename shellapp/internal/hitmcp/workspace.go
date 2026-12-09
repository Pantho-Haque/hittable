package hitmcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hittable/shellapp/internal/hitrun"
)

// workspace is the project the server works on: root holds hittable/, and
// every path a tool takes or returns is inside root/hittable.
type workspace struct {
	root string // symlinks resolved
}

// findRoot is start, or the nearest folder above it that holds hittable/.
// With none, start itself: set_variables and save_request create hittable/
// there.
func findRoot(start string) (string, error) {
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", start)
	}
	abs = hitrun.RealPath(abs)
	if filepath.Base(abs) == "hittable" { // started inside hittable/ itself
		abs = filepath.Dir(abs)
	}
	for dir := abs; ; {
		if fi, err := os.Stat(filepath.Join(dir, "hittable")); err == nil && fi.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs, nil
		}
		dir = parent
	}
}

func (w *workspace) hitDir() string { return filepath.Join(w.root, "hittable") }

func (w *workspace) hitDirExists() bool {
	fi, err := os.Stat(w.hitDir())
	return err == nil && fi.IsDir()
}

func (w *workspace) envPath() string { return filepath.Join(w.hitDir(), "env.json") }

// resolve turns a tool's path into a file under root/hittable. Paths are
// relative to the project root ("hittable/users/create.hit"); a path that
// does not start with hittable/ is taken inside it ("users/create.hit").
// Absolute paths, ~, .. and symlinks that lead outside are refused.
func (w *workspace) resolve(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, `\`, "/"))
	if p == "" || p == "." {
		return w.hitDir(), nil
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || filepath.IsAbs(p) || filepath.VolumeName(p) != "" {
		return "", fmt.Errorf("%s: use a path relative to the project, like hittable/users/create.hit", p)
	}
	clean := filepath.Clean(filepath.FromSlash(p))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s: outside the project's hittable/ folder", p)
	}
	if clean != "hittable" && !strings.HasPrefix(clean, "hittable"+string(filepath.Separator)) {
		clean = filepath.Join("hittable", clean)
	}
	full := filepath.Join(w.root, clean)
	if err := w.confine(full); err != nil {
		return "", fmt.Errorf("%s: %w", p, err)
	}
	return full, nil
}

// confine refuses a path that resolves (symlinks followed) outside hittable/.
func (w *workspace) confine(full string) error {
	if !hitrun.Within(w.hitDir(), full) {
		return fmt.Errorf("outside the project's hittable/ folder")
	}
	return nil
}

// rel is how a path is shown to the client: relative to root, with /.
func (w *workspace) rel(full string) string {
	if r, err := filepath.Rel(w.root, full); err == nil {
		return filepath.ToSlash(r)
	}
	return filepath.ToSlash(full)
}
