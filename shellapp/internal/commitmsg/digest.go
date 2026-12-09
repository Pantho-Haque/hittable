package commitmsg

import (
	"path"
	"strings"
)

// Paths whose diffs are generated or vendored: they rank last when the draft
// picks what to name the commit after.
var demotedPaths = []string{
	"node_modules/", "vendor/", "dist/", "build/", ".next/", "testdata/", "target/",
}

var demotedNames = []string{
	"go.sum", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lockb",
	"composer.lock", "Cargo.lock", "poetry.lock",
}

// IsSecret reports a sensitive-looking file (.env*, *.pem, *.key, id_rsa*,
// *credential*, *secret*). Its diff is never read: it is listed by name with
// its line counts and nothing else.
func IsSecret(p string) bool {
	base := strings.ToLower(path.Base(p))
	switch {
	case strings.HasPrefix(base, ".env"),
		strings.HasPrefix(base, "id_rsa"),
		strings.HasSuffix(base, ".pem"),
		strings.HasSuffix(base, ".key"),
		strings.Contains(base, "credential"),
		strings.Contains(base, "secret"):
		return true
	}
	return false
}

func isDemoted(p string) bool {
	lower := strings.ToLower(p)
	for _, d := range demotedPaths {
		if strings.Contains(lower, d) {
			return true
		}
	}
	base := path.Base(p)
	for _, n := range demotedNames {
		if base == n {
			return true
		}
	}
	return strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".pb.go") ||
		strings.HasSuffix(base, ".lock")
}

// rank scores a file for the draft. Higher wins: generated files sink, files
// under the working root and files declaring new exported symbols rise.
func (d *Digest) rank(c Change) int {
	score := c.Added + c.Removed
	if score > 500 {
		score = 500
	}
	if isDemoted(c.Path) {
		score -= 2000
	}
	if d.Prefix != "" && strings.HasPrefix(c.Path, d.Prefix) {
		score += 1000
	}
	if len(exportedSymbols(c)) > 0 {
		score += 400
	}
	return score
}

// ranked returns the file indexes ordered best first, ties broken by the order
// git listed them so the draft is deterministic.
func (d *Digest) ranked() []int {
	idx := make([]int, len(d.Files))
	scores := make([]int, len(d.Files))
	for i := range d.Files {
		idx[i], scores[i] = i, d.rank(d.Files[i])
	}
	for i := 1; i < len(idx); i++ {
		for j := i; j > 0 && scores[idx[j]] > scores[idx[j-1]]; j-- {
			idx[j], idx[j-1] = idx[j-1], idx[j]
		}
	}
	return idx
}
