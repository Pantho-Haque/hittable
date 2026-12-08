package hitfile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The cases are shared with the web app (tests/unit/fixtures/capture.cases.json,
// which tests/unit/utils/capture.test.ts checks is identical to this file).
func TestCaptureCases(t *testing.T) {
	data, err := os.ReadFile("testdata/capture_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string            `json:"name"`
		Response Response          `json:"response"`
		Capture  map[string]string `json:"capture"`
		Values   map[string]string `json:"values"`
		Warn     []string          `json:"warn"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			res := ApplyCapture(c.Capture, &c.Response)
			if !reflect.DeepEqual(res.Values, c.Values) {
				t.Errorf("values = %v, want %v", res.Values, c.Values)
			}
			var warned []string
			for _, w := range res.Warnings {
				name, _, _ := strings.Cut(w, ": ")
				warned = append(warned, name)
			}
			sort.Strings(warned)
			if len(warned) != len(c.Warn) || (len(warned) > 0 && !reflect.DeepEqual(warned, c.Warn)) {
				t.Errorf("warnings for %v, want %v (%q)", warned, c.Warn, res.Warnings)
			}
		})
	}
}

func TestMergeLocalEnv(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hittable")
	os.MkdirAll(dir, 0o755)
	env := filepath.Join(dir, "env.json")
	local := filepath.Join(dir, LocalEnvFile)
	os.WriteFile(local, []byte(`{"KEEP":"me","TOKEN":"old"}`), 0o600)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("node_modules"), 0o644)

	if err := MergeLocalEnv(env, map[string]string{"TOKEN": "new", "SID": "<s>"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(local)
	want := "{\n  \"KEEP\": \"me\",\n  \"SID\": \"<s>\",\n  \"TOKEN\": \"new\"\n}\n"
	if string(got) != want {
		t.Errorf("env.local.json =\n%s\nwant\n%s", got, want)
	}
	gi, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if string(gi) != "node_modules\nenv.local.json\n" {
		t.Errorf(".gitignore = %q", gi)
	}
	// Listed already: left as it is.
	MergeLocalEnv(env, map[string]string{"X": "1"})
	if gi2, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(gi2) != string(gi) {
		t.Errorf(".gitignore changed again: %q", gi2)
	}
	// A broken file is never replaced.
	os.WriteFile(local, []byte(`{broken`), 0o600)
	if err := MergeLocalEnv(env, map[string]string{"TOKEN": "x"}); err == nil {
		t.Error("broken env.local.json: want error")
	}
	if b, _ := os.ReadFile(local); string(b) != `{broken` {
		t.Errorf("broken file overwritten: %s", b)
	}
	// Nothing to write: no file is created.
	empty := filepath.Join(t.TempDir(), "env.json")
	MergeLocalEnv(empty, nil)
	if _, err := os.Stat(filepath.Join(filepath.Dir(empty), LocalEnvFile)); err == nil {
		t.Error("created env.local.json for no values")
	}
}

func TestHitFileKeepsUnknownKeysAndCapture(t *testing.T) {
	in := `{
  "method": "POST",
  "url": "<<BASE>>/login",
  "headers": {},
  "params": {},
  "body": "",
  "capture": {
    "TOKEN": "$.data.token"
  },
  "response": null,
  "future": {
    "x": [
      1
    ]
  },
  "alpha": "a"
}
`
	h, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if h.Capture["TOKEN"] != "$.data.token" || len(h.Extra) != 2 {
		t.Fatalf("parsed: %+v", h)
	}
	out := string(Marshal(h))
	// Known keys in the shared order, then unknown keys sorted.
	want := strings.Replace(in, `  "future": {
    "x": [
      1
    ]
  },
  "alpha": "a"
`, `  "alpha": "a",
  "future": {
    "x": [
      1
    ]
  }
`, 1)
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}

	// No capture: the key is not written at all.
	h.Capture, h.Extra = nil, nil
	if strings.Contains(string(Marshal(h)), "capture") {
		t.Error("empty capture written")
	}
}
