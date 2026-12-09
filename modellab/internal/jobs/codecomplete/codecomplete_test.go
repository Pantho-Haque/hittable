package codecomplete

import (
	"strings"
	"testing"

	"github.com/hittable/modellab/internal/llm"
)

func TestRequestBoundsAndRoute(t *testing.T) {
	pre := strings.Repeat("line of code\n", 1000) + "func main() {\n\tfmt."
	suf := "\n}\n" + strings.Repeat("more\n", 1000)
	r := Request(Context{Path: "main.go", Prefix: pre, Suffix: suf, Extra: []llm.InfillFile{
		{Filename: ".env", Text: "TOKEN=x"}, {Filename: "a.go", Text: "package a"}, {Filename: "main.go", Text: "dup"},
	}})
	if len(r.InputPrefix) > MaxPrefixBytes || !strings.HasSuffix(r.InputPrefix, "\tfmt.") {
		t.Fatalf("prefix %d bytes, ends %q", len(r.InputPrefix), r.InputPrefix[len(r.InputPrefix)-8:])
	}
	if !strings.HasPrefix(r.InputPrefix, "line of code") {
		t.Fatal("the prefix should start at a line")
	}
	if len(r.InputSuffix) > MaxSuffixBytes || !strings.HasPrefix(r.InputSuffix, "\n}") {
		t.Fatalf("suffix %d bytes", len(r.InputSuffix))
	}
	if len(r.InputExtra) != 1 || r.InputExtra[0].Filename != "a.go" {
		t.Fatalf("extra = %+v (secrets and the file itself must be left out)", r.InputExtra)
	}
	if !r.Priority || r.Temperature != 0 || r.MaxTokens != MaxTokens {
		t.Fatalf("request = %+v", r)
	}
}

func TestAllowed(t *testing.T) {
	for p, want := range map[string]bool{"main.go": true, ".env.local": false, "id_rsa": false, "certs/x.pem": false, "": false} {
		if Allowed(p) != want {
			t.Errorf("Allowed(%q) = %v", p, !want)
		}
	}
}

func TestClean(t *testing.T) {
	cases := []struct{ text, suffix, want string }{
		{"Println(\"hi\")", ")\n}", "Println(\"hi\""},      // the model re-typed the suffix's ")"
		{"x := 1\n\nfunc other() {}", "", "x := 1"},        // stops at a blank line
		{"a\nb\nc\nd\ne\nf\ng\nh", "", "a\nb\nc\nd\ne\nf"}, // at most MaxLines
		{"   \n", "", ""}, // nothing useful
		{"return err   ", "\n}", "return err"},
	}
	for _, c := range cases {
		if got := Clean(c.text, c.suffix); got != c.want {
			t.Errorf("Clean(%q, %q) = %q, want %q", c.text, c.suffix, got, c.want)
		}
	}
}
