package exam

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits on what a commit case may hold: the app bounds its own prompt, and a
// sprawling commit is a poor test of a message.
const (
	maxCaseFiles    = 12
	maxCaseFileSize = 64 << 10
	historyDepth    = 30
)

// BuildCommitsFromRepo turns the last commits of a local repository into
// cases: each with its files before and after, its message, and the subjects
// of the commits before it. Merges, huge commits and binary files are skipped.
func BuildCommitsFromRepo(repo string, n int) ([]CommitCase, error) {
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).Output()
		return string(out), err
	}
	list, err := git("log", "--no-merges", "--format=%H", "-n", fmt.Sprint(n*3))
	if err != nil {
		return nil, fmt.Errorf("git log in %s: %w", repo, err)
	}
	var out []CommitCase
	for _, h := range strings.Fields(list) {
		if len(out) == n {
			break
		}
		msg, _ := git("show", "-s", "--format=%B", h)
		st, err := git("diff-tree", "--no-commit-id", "-r", "--name-status", "--no-renames", h)
		if err != nil {
			continue
		}
		var files []CommitFile
		ok := true
		for _, line := range strings.Split(strings.TrimSpace(st), "\n") {
			parts := strings.SplitN(line, "\t", 2)
			if len(parts) != 2 || len(parts[0]) == 0 {
				continue
			}
			f := CommitFile{Path: parts[1], Status: parts[0][:1]}
			if f.Status != "D" {
				f.New, err = git("show", h+":"+f.Path)
				if err != nil {
					ok = false
					break
				}
			}
			if f.Status != "A" {
				f.Old, err = git("show", h+"^:"+f.Path)
				if err != nil {
					ok = false
					break
				}
			}
			if len(f.Old) > maxCaseFileSize || len(f.New) > maxCaseFileSize || !text(f.Old) || !text(f.New) {
				ok = false
				break
			}
			files = append(files, f)
		}
		if !ok || len(files) == 0 || len(files) > maxCaseFiles {
			continue
		}
		hist, _ := git("log", "--format=%s", "-n", fmt.Sprint(historyDepth), h+"^")
		out = append(out, CommitCase{
			ID: "local-" + h[:12], Repo: filepath.Base(repo), Message: strings.TrimSpace(msg),
			History: reverse(nonEmpty(strings.Split(hist, "\n"))), Files: files,
		})
	}
	return out, nil
}

// Licences whose code may be used for evaluation and training here.
var permissive = []string{"mit", "apache", "bsd", "isc", "unlicense", "zlib", "0bsd", "cc0", "wtfpl", "boost"}

// Permissive reports whether a licence name is one of them.
func Permissive(license string) bool {
	l := strings.ToLower(license)
	for _, p := range permissive {
		if strings.Contains(l, p) {
			return true
		}
	}
	return false
}

// chronicleRow is one row of JetBrains-Research/commit-chronicle.
type chronicleRow struct {
	Repo    string `json:"repo"`
	Hash    string `json:"hash"`
	Date    string `json:"date"` // "02.01.2006 15:04:05"
	License string `json:"license"`
	Message string `json:"message"`
	Mods    []struct {
		ChangeType string  `json:"change_type"`
		OldPath    *string `json:"old_path"`
		NewPath    *string `json:"new_path"`
		Diff       string  `json:"diff"`
	} `json:"mods"`
}

// ChronicleAPI is the dataset viewer endpoint rows are read from.
var ChronicleAPI = "https://datasets-server.huggingface.co/rows"

// BuildChronicle reads `rows` rows of a CommitChronicle split ("test" for
// evaluation, "train" for training data, so the two never overlap), in
// windows of 100 spread evenly from offset to the end of the split (it is
// sorted by repository, so consecutive rows are one project), keeps those from
// permissively licensed repositories, and turns them into cases, at most
// perRepo per repository. Within a window the earlier commits of a repository
// become the history, the way its log would be. The dataset stores diffs with
// indentation stripped, so files are rebuilt from their hunks: enough for a
// staged change to say the same thing, not the original file.
func BuildChronicle(ctx context.Context, split string, offset, rows, n, perRepo int) ([]CommitCase, error) {
	client := &http.Client{Timeout: 60 * time.Second}
	var page func(off, length int) ([]chronicleRow, int, error)
	// The viewer rate-limits; a few patient retries get through.
	retry := func(off, length int) ([]chronicleRow, int, error) {
		var err error
		for attempt := 0; attempt < 4; attempt++ {
			var rs []chronicleRow
			var total int
			if rs, total, err = page(off, length); err == nil {
				return rs, total, nil
			}
			select {
			case <-ctx.Done():
				return nil, 0, ctx.Err()
			case <-time.After(time.Duration(2<<attempt) * time.Second):
			}
		}
		return nil, 0, err
	}
	page = func(off, length int) ([]chronicleRow, int, error) {
		q := url.Values{"dataset": {"JetBrains-Research/commit-chronicle"}, "config": {"default"}, "split": {split},
			"offset": {fmt.Sprint(off)}, "length": {fmt.Sprint(length)}}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ChronicleAPI+"?"+q.Encode(), nil)
		res, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, 0, fmt.Errorf("dataset viewer: %s", res.Status)
		}
		var p struct {
			Rows []struct {
				Row chronicleRow `json:"row"`
			} `json:"rows"`
			Total int    `json:"num_rows_total"`
			Error string `json:"error"`
		}
		if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
			return nil, 0, err
		}
		if p.Error != "" {
			return nil, 0, fmt.Errorf("dataset viewer: %s", p.Error)
		}
		out := make([]chronicleRow, len(p.Rows))
		for i, r := range p.Rows {
			out[i] = r.Row
		}
		return out, p.Total, nil
	}
	first, total, err := retry(offset, 100)
	if err != nil {
		return nil, err
	}
	all := first
	windows := max(1, rows/100)
	stride := max(100, (total-offset)/windows)
	for w := 1; w < windows && offset+w*stride < total; w++ {
		rs, _, err := retry(offset+w*stride, 100)
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			continue // one window lost is fewer rows, not a failed build
		}
		all = append(all, rs...)
	}
	return chronicleCases(all, n, perRepo), nil
}

func chronicleCases(rows []chronicleRow, n, perRepo int) []CommitCase {
	byRepo := map[string][]chronicleRow{}
	var repos []string
	for _, r := range rows {
		if !Permissive(r.License) {
			continue
		}
		if _, seen := byRepo[r.Repo]; !seen {
			repos = append(repos, r.Repo)
		}
		byRepo[r.Repo] = append(byRepo[r.Repo], r)
	}
	var out []CommitCase
	for _, repo := range repos {
		rs := byRepo[repo]
		sort.SliceStable(rs, func(i, j int) bool { return chronicleTime(rs[i].Date).Before(chronicleTime(rs[j].Date)) })
		taken := 0
		for i, r := range rs {
			if len(out) == n {
				return out
			}
			if perRepo > 0 && taken == perRepo {
				break
			}
			if len(r.Mods) == 0 || len(r.Mods) > maxCaseFiles {
				continue
			}
			var files []CommitFile
			for _, m := range r.Mods {
				old, neu := splitDiff(m.Diff)
				f := CommitFile{Old: old, New: neu}
				switch m.ChangeType {
				case "ADD":
					f.Status, f.Path, f.Old = "A", deref(m.NewPath), ""
				case "DELETE":
					f.Status, f.Path, f.New = "D", deref(m.OldPath), ""
				default:
					f.Status, f.Path = "M", deref(m.NewPath)
				}
				if f.Path == "" || len(f.Old)+len(f.New) > 2*maxCaseFileSize {
					files = nil
					break
				}
				files = append(files, f)
			}
			if len(files) == 0 {
				continue
			}
			var hist []string
			for _, h := range rs[max(0, i-historyDepth):i] {
				first, _, _ := strings.Cut(strings.TrimSpace(h.Message), "\n")
				hist = append(hist, first)
			}
			taken++
			out = append(out, CommitCase{
				ID: "cc-" + r.Hash[:min(12, len(r.Hash))], Repo: repo, License: r.License,
				Message: strings.TrimSpace(r.Message), History: hist, Files: files,
			})
		}
	}
	return out
}

// splitDiff rebuilds the two sides of a CommitChronicle hunk list: context
// lines carry no prefix there, removed lines "-", added lines "+".
func splitDiff(d string) (old, neu string) {
	var o, n strings.Builder
	for _, l := range strings.Split(strings.TrimSuffix(d, "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "@@"), strings.HasPrefix(l, `\ No newline`):
		case strings.HasPrefix(l, "-"):
			o.WriteString(l[1:] + "\n")
		case strings.HasPrefix(l, "+"):
			n.WriteString(l[1:] + "\n")
		default:
			o.WriteString(l + "\n")
			n.WriteString(l + "\n")
		}
	}
	return o.String(), n.String()
}

func chronicleTime(s string) time.Time {
	t, _ := time.Parse("02.01.2006 15:04:05", s)
	return t
}

// FIM sources: languages the editor is used for, and folders that are never
// the user's own code.
var (
	fimExt  = map[string]bool{".go": true, ".ts": true, ".tsx": true, ".js": true, ".py": true, ".json": true, ".hit": true, ".rs": true, ".java": true}
	skipDir = map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true, ".next": true, "testdata": true, "target": true, "coverage": true}
)

// BuildFIM cuts n cursors out of the source files under root, reproducibly
// for a given seed: 70% complete the rest of a line from somewhere inside it,
// 30% fill one to three whole lines.
func BuildFIM(root string, n int, seed int64) ([]FIMCase, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (skipDir[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if fimExt[strings.ToLower(filepath.Ext(p))] && !strings.HasSuffix(p, "_test.go") {
			if fi, err := d.Info(); err == nil && fi.Size() < maxCaseFileSize && fi.Size() > 400 {
				files = append(files, p)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no source files under %s", root)
	}
	sort.Strings(files)
	rng := rand.New(rand.NewSource(seed))
	var out []FIMCase
	for tries := 0; len(out) < n && tries < n*20; tries++ {
		p := files[rng.Intn(len(files))]
		b, err := os.ReadFile(p)
		if err != nil || !utf8.Valid(b) {
			continue
		}
		src := string(b)
		lines := strings.SplitAfter(src, "\n")
		if len(lines) < 12 {
			continue
		}
		i := 3 + rng.Intn(len(lines)-6)
		line := lines[i]
		body := strings.TrimSpace(line)
		if len(body) < 12 || strings.HasPrefix(body, "//") || strings.HasPrefix(body, "#") || strings.HasPrefix(body, "*") {
			continue
		}
		at := 0
		for _, l := range lines[:i] {
			at += len(l)
		}
		var target string
		var cut int
		if rng.Intn(10) < 7 {
			indent := len(line) - len(strings.TrimLeft(line, " \t"))
			runes := []rune(strings.TrimRight(line[indent:], "\n"))
			k := 2 + rng.Intn(max(1, len(runes)-4))
			cut = at + indent + len(string(runes[:k]))
			target = string(runes[k:])
		} else {
			k := 1 + rng.Intn(3)
			cut = at
			end := min(i+k, len(lines))
			target = strings.TrimRight(strings.Join(lines[i:end], ""), "\n")
		}
		if strings.TrimSpace(target) == "" {
			continue
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, FIMCase{
			ID: fmt.Sprintf("fim-%s-%d", strings.ReplaceAll(rel, string(filepath.Separator), "_"), i+1), Path: filepath.ToSlash(rel),
			Prefix: src[:cut], Suffix: src[cut+len(target):], Target: target,
		})
	}
	return out, nil
}

func text(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func nonEmpty(xs []string) []string {
	var out []string
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			out = append(out, x)
		}
	}
	return out
}

func reverse(xs []string) []string {
	for i, j := 0, len(xs)-1; i < j; i, j = i+1, j-1 {
		xs[i], xs[j] = xs[j], xs[i]
	}
	return xs
}
