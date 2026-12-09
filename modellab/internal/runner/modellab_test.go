package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hittable/modellab/internal/labhome"
)

// A bumped pin leaves the old runtime directory and the old GGUF behind;
// gc removes both and keeps the current ones.
func TestInstallRemovesOldRuntimesButNeverModels(t *testing.T) {
	f := newFixture(t)
	oldRT := filepath.Join(labhome.Runtime(), "b00042")
	curRT := filepath.Join(labhome.Runtime(), RuntimeTag)
	for _, d := range []string{oldRT, curRT, labhome.Models()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldModel := filepath.Join(labhome.Models(), "qwen2.5-coder-3b-instruct-q4_k_m-OLD.gguf")
	curModel := filepath.Join(labhome.Models(), ModelFileName)
	for _, p := range []string{oldModel, curModel} {
		os.WriteFile(p, []byte("w"), 0o644)
	}

	f.in.gc()

	if _, err := os.Stat(oldRT); err == nil {
		t.Error("the superseded runtime survived gc")
	}
	// models/ holds every version we made: gc must never delete a model file.
	for _, p := range []string{curRT, curModel, oldModel} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("gc removed the current %s: %v", p, err)
		}
	}
}

// MODELLAB_GGUF swaps what the server runs, and what status reports, but
// never where an install writes.
func TestOverrideRunsACandidateWithoutTouchingTheInstall(t *testing.T) {
	home(t)
	cand := filepath.Join(t.TempDir(), "candidate.gguf")
	os.WriteFile(cand, []byte("w"), 0o644)
	t.Setenv(EnvGGUF, cand)

	if ModelPath() != cand {
		t.Fatalf("ModelPath = %q, want the override", ModelPath())
	}
	if pinnedModelPath() == cand {
		t.Fatal("installs must keep writing the pinned path")
	}
	st, _ := Status()
	if st.ModelOverride != cand || !st.ModelInstalled {
		t.Fatalf("status = %+v", st)
	}
}

// NewPrivate starts its own server for the given file, never adopts one and
// leaves nothing running after Close.
func TestNewPrivateRunsTheGivenModel(t *testing.T) {
	stub := stubSupervisor(t)
	s := NewPrivate(stub.modelPath)
	s.bin, s.preArgs, s.extraEnv, s.ready, s.poll = stub.bin, stub.preArgs, stub.extraEnv, stub.ready, stub.poll
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := s.Endpoint(ctx); err != nil {
		t.Fatal(err)
	}
	pid, _, ok := s.Running()
	if !ok || !s.solo || !s.noAdopt {
		t.Fatalf("running=%v solo=%v noAdopt=%v", ok, s.solo, s.noAdopt)
	}
	if _, err := os.Stat(labhome.RunFile()); err == nil {
		t.Error("a private server must not write the shared run file")
	}
	s.Close()
	waitGone(t, pid)
}

// While the model is not published, enable installs the runtime alone and
// the preview counts no model bytes.
func TestUnpublishedModelInstallsTheRuntimeOnly(t *testing.T) {
	f := newFixture(t)
	f.in.noModel = true
	if err := f.in.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pinnedModelPath()); err == nil {
		t.Fatal("no model may be downloaded before it is published")
	}
	if !runtimeVerified(f.in.runtime.sum, f.in.goos) {
		t.Fatal("the runtime should be installed")
	}
	if !ModelPublished() {
		p, err := Preview()
		if err != nil {
			t.Fatal(err)
		}
		if p.ModelPublished || p.ModelPresent || p.DownloadBytes != p.RuntimeBytes {
			t.Fatalf("preview = %+v", p)
		}
	}
}
