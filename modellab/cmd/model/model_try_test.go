package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hittable/modellab/internal/labhome"
	"github.com/hittable/modellab/internal/runner"
)

func fakeRuntime(t *testing.T) {
	t.Helper()
	t.Setenv(labhome.EnvHome, t.TempDir())
	t.Setenv(runner.EnvGGUF, "")
	os.MkdirAll(filepath.Dir(runner.ServerPath()), 0o755)
	os.WriteFile(runner.ServerPath(), []byte("#!/bin/sh\n"), 0o755)
}

func TestTryModelResolution(t *testing.T) {
	t.Setenv(labhome.EnvHome, t.TempDir())
	if _, err := tryModel(); err == nil || !strings.Contains(err.Error(), "runtime is not installed") {
		t.Fatalf("no runtime: %v", err)
	}

	fakeRuntime(t)
	flagTryGGUF = ""
	if _, err := tryModel(); err == nil || (!runner.ModelPublished() && !strings.Contains(err.Error(), "not published yet")) {
		t.Fatalf("nothing to run: %v", err)
	}

	env := filepath.Join(t.TempDir(), "env.gguf")
	os.WriteFile(env, []byte("w"), 0o644)
	t.Setenv(runner.EnvGGUF, env)
	if p, err := tryModel(); err != nil || p != env {
		t.Fatalf("MODELLAB_GGUF: %q %v", p, err)
	}

	flag := filepath.Join(t.TempDir(), "flag.gguf")
	os.WriteFile(flag, []byte("w"), 0o644)
	flagTryGGUF = flag
	defer func() { flagTryGGUF = "" }()
	if p, err := tryModel(); err != nil || p != flag {
		t.Fatalf("--gguf wins: %q %v", p, err)
	}
}

// With nothing staged, `model test` describes a built-in sample change.
func TestCommitDigestFallsBackToASample(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	d, cleanup, err := commitDigest(t.TempDir()) // not a repository at all
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if len(d.Files) != 1 || !strings.Contains(d.Files[0].Path, "ratelimit") || !d.Convention {
		t.Fatalf("digest = %+v", d)
	}
}
