// Package hithome resolves the app's state directory, ~/.hittable, and the
// fixed layout inside it. It exists so that no other package ever writes a
// literal "~/.hittable": one root means "delete everything" is one RemoveAll,
// and $HITTABLE_HOME lets every test point the whole tree at a t.TempDir().
//
// Non-goals: this package holds no state, reads no files, parses nothing and
// never touches the network. The only I/O it performs is the MkdirAll in
// EnsureDirs. What lives under these paths is entirely the caller's business.
package hithome

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// EnvHome is the environment variable that overrides the root directory.
const EnvHome = "HITTABLE_HOME"

// Dir is the app state root: $HITTABLE_HOME when set, else ~/.hittable. If the
// user's home directory cannot be determined the relative ".hittable" is
// returned rather than an error — callers are path builders, not error
// handlers, and a failing MkdirAll later reports the real problem.
func Dir() string {
	if v := strings.TrimSpace(os.Getenv(EnvHome)); v != "" {
		return v
	}
	// A test that forgot HITTABLE_HOME must never read or write the
	// developer's real state (extensions, settings, logs).
	if testing.Testing() {
		return filepath.Join(os.TempDir(), fmt.Sprintf("hittable-test-home-%d", os.Getpid()))
	}
	return userDir()
}

// userDir is ~/.hittable, the default outside tests.
func userDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".hittable"
	}
	return filepath.Join(home, ".hittable")
}

// Tmp holds in-progress downloads (<name>.part) and nothing else, so it can be
// swept at the start of any run.
func Tmp() string { return filepath.Join(Dir(), "tmp") }

// Logs holds process logs.
func Logs() string { return filepath.Join(Dir(), "logs") }

// Node is where hittable 3.5 downloaded a private Node.js; it is only read
// (and cleaned up) now that extensions use the machine's Node.
func Node() string { return filepath.Join(Dir(), "node") }

// Extensions holds installed VS Code extensions (one directory each) and
// their index, extensions.json.
func Extensions() string { return filepath.Join(Dir(), "extensions") }

// ExtData holds what extensions store at runtime: globalState, secrets,
// storage folders, output logs.
func ExtData() string { return filepath.Join(Dir(), "extdata") }

// SettingsPath is the user settings file extensions read through
// vscode.workspace.getConfiguration (VS Code's settings.json format).
func SettingsPath() string { return filepath.Join(Dir(), "settings.json") }

// EnsureDirs creates the root and every sub-directory of the layout. It is
// idempotent and safe to call from several processes at once.
func EnsureDirs() error {
	for _, d := range []string{Dir(), Tmp(), Logs(), Extensions(), ExtData()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}
