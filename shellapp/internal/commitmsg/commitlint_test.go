package commitmsg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRulesReadsTheRepositoryConfig(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, ".git"), 0o755)
	sub := filepath.Join(root, "shellapp", "internal")
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(root, "commitlint.config.js"), []byte(`module.exports = {
  extends: ['@commitlint/config-conventional'],
  rules: {
    // 'type-enum': [2, 'always', ['nope']],
    'type-enum': [2, 'always', ['feat', 'fix', 'chore', "docs"]],
    'scope-enum': [2, 'always', ['web', 'shellapp']],
    'header-max-length': [2, 'always', 100],
  },
};`), 0o644)

	r, path, found := LoadRules(sub)
	if !found || filepath.Base(path) != "commitlint.config.js" {
		t.Fatalf("found=%v path=%q", found, path)
	}
	if strings.Join(r.Types, ",") != "feat,fix,chore,docs" || strings.Join(r.Scopes, ",") != "web,shellapp" || r.MaxHeader != 100 {
		t.Fatalf("rules = %+v", r)
	}
	if err := Validate("feat(api): add a thing", r); err == nil || !strings.Contains(err.Error(), "scope-enum") {
		t.Fatalf("scope outside the enum: %v", err)
	}
	if fixed, ok := Repair("feat(api): add a thing", r, "feat"); !ok || fixed != "feat: add a thing" {
		t.Fatalf("Repair = %q, %v (an unknown scope is dropped)", fixed, ok)
	}
	if Validate("feat(web): add a thing", r) != nil {
		t.Fatal("an allowed scope must pass")
	}
}

func TestLoadRulesVariants(t *testing.T) {
	cases := map[string]struct {
		file, body string
		check      func(Rules) bool
	}{
		"json rc": {".commitlintrc.json", `{"rules":{"type-enum":[2,"always",["feat","fix"]]}}`,
			func(r Rules) bool { return len(r.Types) == 2 && len(r.Scopes) == 0 }},
		"disabled rule keeps the default": {"commitlint.config.js", `module.exports = {rules: {'type-enum': [0, 'always', ['x']]}}`,
			func(r Rules) bool { return len(r.Types) == len(DefaultRules().Types) }},
		"computed value keeps the default": {"commitlint.config.js", `module.exports = {rules: {'scope-enum': [2, 'always', scopes()]}}`,
			func(r Rules) bool { return len(r.Scopes) == 0 }},
		"package.json": {"package.json", `{"name":"x","commitlint":{"rules":{"header-max-length":[2,"always",88]}}}`,
			func(r Rules) bool { return r.MaxHeader == 88 }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, c.file), []byte(c.body), 0o644)
			r, _, found := LoadRules(dir)
			if !found || !c.check(r) {
				t.Fatalf("found=%v rules=%+v", found, r)
			}
		})
	}
}

// A config above the repository root belongs to some other project.
func TestLoadRulesStopsAtTheRepositoryRoot(t *testing.T) {
	outer := t.TempDir()
	os.WriteFile(filepath.Join(outer, "commitlint.config.js"), []byte(`module.exports = {rules: {'type-enum': [2, 'always', ['x']]}}`), 0o644)
	repo := filepath.Join(outer, "repo")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	if _, _, found := LoadRules(repo); found {
		t.Fatal("a config outside the repository was used")
	}
}
