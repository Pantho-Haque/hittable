package commitmsg

import (
	"context"
	"strings"
	"testing"

	"github.com/hittable/modellab/internal/llm"
)

func TestBuildRequestTurnsThinkingOffAndShowsRecentSubjects(t *testing.T) {
	d := draftDigest()
	d.Recent = []string{"feat(gitpanel): fold unchanged lines", "fix(editor): keep the cursor on undo"}
	req := BuildRequest(d, Options{Rules: DefaultRules()})
	if !req.NoThinking {
		t.Fatal("commit drafts must turn thinking off")
	}
	if !strings.Contains(req.System, "for style only") || !strings.Contains(req.System, "fold unchanged lines") {
		t.Fatalf("recent subjects missing from the system prompt:\n%s", req.System)
	}
	r := DefaultRules()
	r.Scopes = []string{"web", "shellapp"}
	if s := BuildRequest(d, Options{Rules: r}).System; !strings.Contains(s, "Allowed scopes: web, shellapp") {
		t.Fatalf("scope-enum not offered:\n%s", s)
	}
}

func TestRecentSkipsMergesAndUnconventionalSubjects(t *testing.T) {
	got := recent([]string{"Merge branch 'x'", "feat: a", "wip", "fix(ui): b", "Revert \"feat: a\"", "docs: c", "chore: d", "test: e", "ci: f"}, true)
	if strings.Join(got, "|") != "feat: a|fix(ui): b|docs: c|chore: d|test: e" {
		t.Fatalf("recent = %q", got)
	}
}

func TestClientDrafterAppliesTheConfig(t *testing.T) {
	f := llm.NewFake("feat(gitpanel): the message")
	temp := 0.55
	ClientDrafter{Client: f, Budget: 3000, Temperature: &temp}.DraftStream(context.Background(), draftDigest(), Options{}, nil)
	req, ok := f.LastRequest()
	if !ok || req.Temperature != 0.55 {
		t.Fatalf("temperature = %v, want the config's 0.55", req.Temperature)
	}
	if (Options{Budget: 3000}).budget() != 3000 || (Options{}).budget() != DefaultBudget {
		t.Fatal("budget defaults")
	}
}

// The one-shot example's subject matter in an answer about another change is
// a copy, not a description: the bullet goes, and a subject sinks the answer.
func TestShotLeaksAreRejected(t *testing.T) {
	d := draftDigest()
	sp := buildSpec(d)
	if !leaksShot("- Added internal/httpcache to store HTTP responses on disk.", sp) {
		t.Fatal("the example's package must be rejected")
	}
	if !leaksShot("- Added WALKTHROUGH.md for the new cache and fetch features.", sp) {
		t.Fatal("the example's subject matter must be rejected")
	}
	if leaksShot("- Added the panel's compose flow.", sp) {
		t.Fatal("an ordinary line is fine")
	}
	f := llm.NewFake("feat(gitpanel): cache http responses on disk\n\n- Added caching.")
	if m, _ := Draft(context.Background(), f, d, Options{}); m.Source != SourceHeuristic {
		t.Fatalf("a copied subject must fall back to the draft, got %+v", m)
	}
}
