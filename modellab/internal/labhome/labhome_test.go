package labhome

import (
	"path/filepath"
	"testing"
)

func TestEverythingStaysInsideTheFolder(t *testing.T) {
	root := t.TempDir()
	t.Setenv(EnvHome, root)
	for _, p := range []string{Runtime(), Models(), Run(), Tmp(), Logs(), ConfigPath()} {
		if rel, err := filepath.Rel(root, p); err != nil || rel == ".." || filepath.IsAbs(rel) || rel[:2] == ".." {
			t.Errorf("%s is outside %s", p, root)
		}
	}
}
