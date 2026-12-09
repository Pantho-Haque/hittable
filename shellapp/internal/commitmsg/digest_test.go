package commitmsg

import "testing"

// Generated and vendored files rank below source, so the draft never names a
// commit after a lockfile.
func TestRankDemotesGeneratedFiles(t *testing.T) {
	for _, path := range []string{"web/package-lock.json", "web/node_modules/dep/index.js", "shellapp/go.sum", "web/dist/bundle.min.js"} {
		d := &Digest{
			Prefix: "shellapp/",
			Files: []Change{
				{Path: path, Status: 'M', Added: 4000, Removed: 900},
				{Path: "shellapp/ui/view.go", Status: 'M', Added: 5, Removed: 1},
			},
		}
		if got := d.ranked(); got[0] != 1 {
			t.Errorf("%s outranked the source file: order %v", path, got)
		}
	}
}

// Files under the working root rank first: this monorepo's staged diff is
// repo-wide, so pressing c in shellapp must not name the web app's churn.
func TestRankPutsPrefixFilesFirst(t *testing.T) {
	d := &Digest{
		Prefix: "shellapp/",
		Files: []Change{
			{Path: "web/app.ts", Status: 'M', Added: 100, Removed: 40},
			{Path: "shellapp/ui/view.go", Status: 'M', Added: 5, Removed: 1},
		},
	}
	if got := d.ranked(); got[0] != 1 {
		t.Errorf("a file under Prefix should rank first: order %v", got)
	}
}

func TestIsSecret(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{".env", true},
		{"shellapp/.env.local", true},
		{"certs/server.pem", true},
		{"certs/tls.key", true},
		{"deploy/id_rsa", true},
		{"deploy/id_rsa.pub", true},
		{"config/aws-credentials.json", true},
		{"internal/envfile/envfile.go", false},
		{"ui/theme/theme.go", false},
		{"docs/environment.md", false},
	}
	for _, tt := range tests {
		if got := IsSecret(tt.path); got != tt.want {
			t.Errorf("IsSecret(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}
