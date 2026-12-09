// Package labhome is the one place that knows where modellab keeps things on
// disk. Everything lives inside the modellab folder itself, never in the
// app's ~/.hittable:
//
//	modellab/runtime/<tag>/   the llama.cpp server program (downloaded by `./lab setup`)
//	modellab/models/          every model file: the base and each version we make
//	modellab/logs/            server logs
//	modellab/.state/          run files and half-finished downloads (safe to delete)
//
// $MODELLAB_DIR overrides the folder; tests point it at a temporary one.
package labhome

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// EnvHome is the environment variable that overrides the modellab folder.
const EnvHome = "MODELLAB_DIR"

// Dir is the modellab folder: $MODELLAB_DIR, else the nearest folder at or
// above the working directory that holds the `lab` script.
func Dir() string {
	if v := strings.TrimSpace(os.Getenv(EnvHome)); v != "" {
		return v
	}
	// A test that forgot MODELLAB_DIR must never start a real model.
	if testing.Testing() && os.Getenv("MODELLAB_REAL_MODEL") == "" {
		return filepath.Join(os.TempDir(), fmt.Sprintf("modellab-test-%d", os.Getpid()))
	}
	if wd, err := os.Getwd(); err == nil {
		for d := wd; ; d = filepath.Dir(d) {
			if _, err := os.Stat(filepath.Join(d, "lab")); err == nil {
				if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
					return d
				}
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	return "."
}

// Runtime holds version-tagged llama.cpp installs plus the "current" file.
func Runtime() string { return filepath.Join(Dir(), "runtime") }

// RuntimeTag is the folder for one llama.cpp version.
func RuntimeTag(tag string) string { return filepath.Join(Runtime(), tag) }

// RuntimeCurrent is the text file naming the active llama.cpp version.
func RuntimeCurrent() string { return filepath.Join(Runtime(), "current") }

// Models holds every model file.
func Models() string { return filepath.Join(Dir(), "models") }

// Model is the path of one model file by name.
func Model(name string) string { return filepath.Join(Models(), name) }

// Run holds the descriptor of a running server (pid, port, model).
func Run() string { return filepath.Join(Dir(), ".state", "run") }

// RunFile is the descriptor of a supervised server process.
func RunFile() string { return filepath.Join(Run(), "llama.json") }

// Tmp holds half-finished downloads (<name>.part) and nothing else.
func Tmp() string { return filepath.Join(Dir(), ".state", "tmp") }

// Logs holds server logs.
func Logs() string { return filepath.Join(Dir(), "logs") }

// ConfigPath is an optional settings file (a remote endpoint to test instead
// of a local server).
func ConfigPath() string { return filepath.Join(Dir(), "config.json") }

// EnsureDirs creates every folder above. It is safe to call repeatedly.
func EnsureDirs() error {
	for _, d := range []string{Dir(), Runtime(), Models(), Run(), Tmp(), Logs()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}
