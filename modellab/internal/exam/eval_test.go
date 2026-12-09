package exam

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeServer answers like llama-server: /health, chat (a commit message, a
// JSON body or an explanation, by what the prompt asks for) and /infill.
func fakeServer(t *testing.T) *Target {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req map[string]any
		json.Unmarshal(b, &req)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/health":
			io.WriteString(w, `{"status":"ok"}`)
		case "/infill":
			io.WriteString(w, `{"content":"Println(\"hi\")","stop":true}`)
		default:
			text := "feat: add greeting helper\n\n- add hello in greet.go"
			switch {
			case req["response_format"] != nil:
				text = `{"name":"Ada","address":{"city":"Paris"},"id":"<<USER_ID>>"}`
			case strings.Contains(string(b), "explain HTTP responses"):
				text = "The token has expired, so the server refused the request. Sign in again to get a new token."
			}
			out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": text}, "finish_reason": "stop"}}})
			w.Write(out)
		}
	}))
	t.Cleanup(srv.Close)
	return Connect("fake", srv.URL, "")
}

func needGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

func commitCase() CommitCase {
	return CommitCase{
		ID: "c1", Message: "feat(greet): add greeting helper",
		History: []string{"feat(greet): start", "fix(greet): typo", "chore: tidy", "feat(api): users", "docs: readme"},
		Files: []CommitFile{
			{Path: "greet/greet.go", Status: "A", New: "package greet\n\n// Hello greets.\nfunc Hello(name string) string { return \"hi \" + name }\n"},
			{Path: "README.md", Status: "M", Old: "# x\n", New: "# x\n\nGreets people.\n"},
		},
	}
}

func TestRunCommitsWithAModelAndWithTheHeuristic(t *testing.T) {
	needGit(t)
	tg := fakeServer(t)
	for _, client := range []struct {
		name string
		t    *Target
	}{{"model", tg}, {"heuristic", &Target{}}} {
		s, cases, err := RunCommits(context.Background(), client.t.Client, []CommitCase{commitCase()}, nil)
		if err != nil {
			t.Fatalf("%s: %v", client.name, err)
		}
		if s.N != 1 || len(cases) != 1 {
			t.Fatalf("%s: n=%d cases=%d", client.name, s.N, len(cases))
		}
		if sum := s.ModelRate + s.RepairedRate + s.FallbackRate; sum < 0.999 || sum > 1.001 {
			t.Fatalf("%s: sources add up to %v", client.name, sum)
		}
		if s.ValidRate != 1 {
			t.Errorf("%s: the final message must always be valid, got %v (%s)", client.name, s.ValidRate, cases[0].Got)
		}
		if client.name == "heuristic" && s.FallbackRate != 1 {
			t.Errorf("the heuristic is all fallback, got %+v", s)
		}
	}
}

func TestReplayStagesTheCase(t *testing.T) {
	needGit(t)
	dir, err := Replay(commitCase())
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	out, _ := exec.Command("git", "-C", dir, "diff", "--cached", "--name-status").Output()
	if !strings.Contains(string(out), "A\tgreet/greet.go") || !strings.Contains(string(out), "M\tREADME.md") {
		t.Fatalf("staged:\n%s", out)
	}
	log, _ := exec.Command("git", "-C", dir, "log", "--format=%s").Output()
	if n := len(strings.Split(strings.TrimSpace(string(log)), "\n")); n != 5 {
		t.Fatalf("history has %d commits, want 5:\n%s", n, log)
	}
	if _, err := Replay(CommitCase{Files: []CommitFile{{Path: "../escape", Status: "A", New: "x"}}}); err == nil {
		t.Fatal("a path outside the repo must be refused")
	}
}

func TestRunFIMScores(t *testing.T) {
	tg := fakeServer(t)
	cases := []FIMCase{
		{ID: "hit", Path: "main.go", Prefix: "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.", Suffix: "\n}\n", Target: `Println("hi")`},
		{ID: "miss", Path: "main.go", Prefix: "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.", Suffix: "\n}\n", Target: `Printf("%d", 1)`},
	}
	s, out := RunFIM(context.Background(), tg.Client, cases, nil)
	if s.N != 2 || s.Exact != 0.5 || s.FirstLine != 0.5 || s.ParseRate != 1 || s.EmptyRate != 0 {
		t.Fatalf("score = %+v", s)
	}
	if !out[0].Marks["exact"] || out[1].Marks["exact"] {
		t.Fatalf("marks = %+v / %+v", out[0].Marks, out[1].Marks)
	}
}

func TestRunBodiesAndExplain(t *testing.T) {
	tg := fakeServer(t)
	bs, _ := RunBodies(context.Background(), tg.Client, []BodyCase{{
		ID: "b", Instruction: "a user with a city", Method: "POST", URL: "<<BASE_URL>>/users",
		EnvKeys: []string{"BASE_URL", "USER_ID"}, ExpectKeys: []string{"name", "address.city", "email"}, Templates: []string{"<<USER_ID>>"},
	}}, nil)
	if bs.JSONValid != 1 || bs.TemplatesKept != 1 || bs.NoInvented != 1 || bs.KeyRecall < 0.66 || bs.KeyRecall > 0.67 {
		t.Fatalf("body score = %+v", bs)
	}
	es, _ := RunExplain(context.Background(), tg.Client, []ExplainCase{{
		ID: "e", Method: "GET", URL: "/me", Status: 401, StatusText: "Unauthorized", Mentions: []string{"token|credential", "expired", "rate limit"},
	}}, nil)
	if es.ShapeOK != 1 || es.MentionRecall < 0.66 || es.MentionRecall > 0.67 {
		t.Fatalf("explain score = %+v", es)
	}
}

func TestReportSaveJournalAndGates(t *testing.T) {
	dir := t.TempDir()
	journal := filepath.Join(dir, "JOURNAL.md")
	os.WriteFile(journal, []byte("# Journal\n\n## Runs\n\n- older entry\n"), 0o644)

	cur := Report{Model: "current", Commit: &CommitScore{N: 10, ModelRate: 0.6, FallbackRate: 0.3, ValidRate: 1, SubjectF1: 0.3},
		FIM: &FIMScore{N: 10, FirstLine: 0.2, ParseRate: 0.9}}
	cand := Report{Model: "cand", Commit: &CommitScore{N: 10, ModelRate: 0.7, FallbackRate: 0.2, ValidRate: 1, SubjectF1: 0.35},
		FIM: &FIMScore{N: 10, FirstLine: 0.15, ParseRate: 0.9}, Body: &BodyScore{N: 5, JSONValid: 1, KeyRecall: 0.8}}
	gates := Gates(cand, []Report{cur})
	got := map[string]bool{}
	for _, g := range gates {
		got[g.Task] = g.Pass
	}
	if !got["commit"] || got["fim"] || !got["body"] {
		t.Fatalf("gates = %+v", gates)
	}

	path, err := cand.Save(filepath.Join(dir, "results"), []CaseResult{{Task: "fim", ID: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".json", ".md", "-cases.jsonl"} {
		if _, err := os.Stat(strings.TrimSuffix(path, ".json") + suffix); err != nil {
			t.Errorf("missing %s: %v", suffix, err)
		}
	}
	latest, err := LoadLatest(filepath.Join(dir, "results"))
	if err != nil || latest["cand"].Commit == nil {
		t.Fatalf("LoadLatest = %+v, %v", latest, err)
	}
	if err := Journal(journal, "run", cand.Summary()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(journal)
	if i, j := strings.Index(string(b), "· run ·"), strings.Index(string(b), "older entry"); i < 0 || i > j {
		t.Fatalf("the new entry must be first under ## Runs:\n%s", b)
	}
	if !strings.Contains(Table([]Report{cur, cand}), "| fim · first line | 20% | 15% |") {
		t.Fatalf("table:\n%s", Table([]Report{cur, cand}))
	}
}

func TestChronicleKeepsPermissiveReposAndRebuildsFiles(t *testing.T) {
	p := func(s string) *string { return &s }
	row := func(repo, lic, date, msg string) chronicleRow {
		r := chronicleRow{Repo: repo, Hash: "abcdef1234567890", Date: date, License: lic, Message: msg}
		r.Mods = append(r.Mods, struct {
			ChangeType string  `json:"change_type"`
			OldPath    *string `json:"old_path"`
			NewPath    *string `json:"new_path"`
			Diff       string  `json:"diff"`
		}{"MODIFY", p("a.go"), p("a.go"), "@@ -1,3 +1,3 @@\nfunc a() {\n-return 1\n+return 2\n}\n"})
		return r
	}
	cases := chronicleCases([]chronicleRow{
		row("x/gpl", "GNU General Public License v3.0", "01.01.2020 10:00:00", "fix: one"),
		row("x/mit", "MIT License", "02.01.2020 10:00:00", "feat: second"),
		row("x/mit", "MIT License", "01.01.2020 10:00:00", "feat: first"),
	}, 10, 0)
	if len(cases) != 2 {
		t.Fatalf("got %d cases, want the two MIT ones", len(cases))
	}
	if cases[1].Message != "feat: second" || len(cases[1].History) != 1 || cases[1].History[0] != "feat: first" {
		t.Fatalf("history should be the earlier commit: %+v", cases[1])
	}
	if f := cases[0].Files[0]; f.Old != "func a() {\nreturn 1\n}\n" || f.New != "func a() {\nreturn 2\n}\n" {
		t.Fatalf("rebuilt sides: %q / %q", f.Old, f.New)
	}
}

func TestBuildFIMIsReproducible(t *testing.T) {
	dir := t.TempDir()
	var src strings.Builder
	src.WriteString("package x\n\n")
	for i := 0; i < 40; i++ {
		src.WriteString("func f" + string(rune('a'+i%26)) + "() int {\n\treturn compute(1, 2, 3)\n}\n\n")
	}
	os.WriteFile(filepath.Join(dir, "x.go"), []byte(src.String()), 0o644)
	os.MkdirAll(filepath.Join(dir, "node_modules"), 0o755)
	os.WriteFile(filepath.Join(dir, "node_modules", "y.js"), []byte(src.String()), 0o644)

	a, err := BuildFIM(dir, 8, 7)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := BuildFIM(dir, 8, 7)
	if len(a) != 8 {
		t.Fatalf("got %d cases", len(a))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatal("same seed, different cases")
		}
		if a[i].Prefix+a[i].Target+a[i].Suffix != src.String() {
			t.Fatalf("case %s does not reassemble the file", a[i].ID)
		}
		if strings.Contains(a[i].Path, "node_modules") {
			t.Fatal("node_modules must be skipped")
		}
	}
}

func TestRegistryAndResolve(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	os.WriteFile(path, []byte(`{"models":[{"name":"m","repo":"o/r","revision":"main","file":"m.gguf","bytes":1}]}`), 0o644)
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resolve(context.Background(), reg, "m", nil); err == nil || !strings.Contains(err.Error(), "pin") {
		t.Fatalf("an unpinned model must not download: %v", err)
	}
	local := filepath.Join(dir, "x.gguf")
	os.WriteFile(local, []byte("w"), 0o644)
	if p, m, err := Resolve(context.Background(), reg, local, nil); err != nil || p != local || m.Name != "x" {
		t.Fatalf("local file: %q %+v %v", p, m, err)
	}
}
