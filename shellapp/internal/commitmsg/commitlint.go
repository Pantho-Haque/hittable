package commitmsg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// commitlintFiles are the names commitlint looks for, in its own order.
var commitlintFiles = []string{
	".commitlintrc", ".commitlintrc.json", ".commitlintrc.yaml", ".commitlintrc.yml",
	".commitlintrc.js", ".commitlintrc.cjs", ".commitlintrc.mjs", ".commitlintrc.ts",
	"commitlint.config.js", "commitlint.config.cjs", "commitlint.config.mjs", "commitlint.config.ts",
}

// LoadRules reads the repository's commitlint configuration, searching from
// dir up to the repository root (the first folder holding .git). It returns
// DefaultRules with the three rules a message generator needs taken from the
// file — type-enum, scope-enum and header-max-length — and the path it read.
//
// The file is read, not run: JavaScript configs are matched with patterns
// for the common `rules: { 'type-enum': [2, 'always', [...]] }` shape, and a
// rule this cannot read keeps its default. found is false when there is no
// configuration at all.
func LoadRules(dir string) (r Rules, path string, found bool) {
	r = DefaultRules()
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // filepath.Dir walks a relative path the wrong way
	}
	for d := dir; d != ""; {
		for _, name := range commitlintFiles {
			p := filepath.Join(d, name)
			if b, err := os.ReadFile(p); err == nil {
				return applyCommitlint(r, string(b)), p, true
			}
		}
		if b, err := os.ReadFile(filepath.Join(d, "package.json")); err == nil {
			var pkg struct {
				Commitlint json.RawMessage `json:"commitlint"`
			}
			if json.Unmarshal(b, &pkg) == nil && len(pkg.Commitlint) > 0 {
				return applyCommitlint(r, string(pkg.Commitlint)), filepath.Join(d, "package.json"), true
			}
		}
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			break // the repository root: a config above it is not this repo's
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return r, "", false
}

// A rule is `'name': [level, 'always'|'never', value]` in JS, JSON or YAML
// flow style. Level 0 turns it off.
func ruleRe(name string) *regexp.Regexp {
	return regexp.MustCompile(`["']?` + regexp.QuoteMeta(name) + `["']?\s*:\s*\[\s*([012])\s*,\s*["'](always|never)["']\s*,\s*`)
}

var (
	typeEnumRe  = ruleRe("type-enum")
	scopeEnumRe = ruleRe("scope-enum")
	headerMaxRe = ruleRe("header-max-length")
	quotedRe    = regexp.MustCompile(`["']([^"']+)["']`)
	numberRe    = regexp.MustCompile(`^\s*(\d+)`)
)

func applyCommitlint(r Rules, src string) Rules {
	src = stripLineComments(src)
	if list, ok := enumRule(typeEnumRe, src); ok && len(list) > 0 {
		r.Types = list
	}
	if list, ok := enumRule(scopeEnumRe, src); ok {
		r.Scopes = list
	}
	if m := headerMaxRe.FindStringSubmatchIndex(src); m != nil && src[m[2]:m[3]] != "0" {
		if n := numberRe.FindStringSubmatch(src[m[1]:]); n != nil {
			if v, err := strconv.Atoi(n[1]); err == nil && v > 10 {
				r.MaxHeader = v
			}
		}
	}
	return r
}

// enumRule reads the array value of an enum rule that is on and "always".
func enumRule(re *regexp.Regexp, src string) ([]string, bool) {
	m := re.FindStringSubmatchIndex(src)
	if m == nil || src[m[2]:m[3]] == "0" || src[m[4]:m[5]] != "always" {
		return nil, false
	}
	rest := src[m[1]:]
	if !strings.HasPrefix(rest, "[") {
		return nil, false // a function or a variable: not readable without running it
	}
	end := strings.IndexByte(rest, ']')
	if end < 0 {
		return nil, false
	}
	var out []string
	for _, q := range quotedRe.FindAllStringSubmatch(rest[:end], -1) {
		out = append(out, q[1])
	}
	return out, true
}

// stripLineComments drops // comments outside strings, so a commented-out
// rule is not read as a live one.
func stripLineComments(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		inQuote := rune(0)
		cut := len(line)
		for i, c := range line {
			switch {
			case inQuote != 0:
				if c == inQuote {
					inQuote = 0
				}
			case c == '"' || c == '\'' || c == '`':
				inQuote = c
			case c == '/' && i+1 < len(line) && line[i+1] == '/':
				cut = i
			}
			if cut != len(line) {
				break
			}
		}
		b.WriteString(line[:cut] + "\n")
	}
	return b.String()
}
