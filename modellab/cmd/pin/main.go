// Command pin points the app at a published model: it reads the commit, size
// and SHA-256 of the GGUF from the Hugging Face API and writes them into
// internal/runner/artifacts.go and models/models.json. Run from the modellab folder
// after publish.sh has uploaded the file:
//
//	go run ./cmd/pin                      # Pantho-Haque/hittable-0.8b-GGUF @ main
//	go run ./cmd/pin --revision <commit> --ram 1150000000
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/hittable/modellab/internal/exam"
	"github.com/hittable/modellab/internal/runner"
)

const (
	artifactsGo = "internal/runner/artifacts.go"
	modelsJSON  = "models/models.json"
)

// API is the Hugging Face API base, a variable so the test can point it elsewhere.
var API = "https://huggingface.co/api/models/"

func main() {
	repo := flag.String("repo", runner.ModelRepo, "Hugging Face model repo")
	revision := flag.String("revision", "main", "a branch or commit; a branch is resolved to its commit")
	file := flag.String("file", runner.ModelFileName, "the GGUF in the repo")
	ram := flag.Int64("ram", 0, "measured resident bytes while generating (from `hittable model test`); 0 keeps the estimate")
	flag.Parse()

	p, err := lookup(*repo, *revision, *file)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pin:", err)
		os.Exit(1)
	}
	if err := writeArtifacts(artifactsGo, p, *ram); err != nil {
		fmt.Fprintln(os.Stderr, "pin:", err)
		os.Exit(1)
	}
	if err := writeRegistry(modelsJSON, p); err != nil {
		fmt.Fprintln(os.Stderr, "pin:", err)
		os.Exit(1)
	}
	fmt.Printf("pinned %s @ %s\n  %s · %d bytes · sha256 %s\n\nNext:\n"+
		"  go test ./internal/llmhost/          the artifact table is well formed\n"+
		"  go build ./cmd/hittable && ././lab setup --dry-run\n"+
		"  then record it in JOURNAL.md\n", p.Repo, p.Revision, p.File, p.Bytes, p.SHA256)
}

// Pin is one published file, by commit.
type Pin struct {
	Repo, Revision, File, SHA256 string
	Bytes                        int64
}

func lookup(repo, revision, file string) (Pin, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	get := func(url string, v any) error {
		res, err := client.Get(url)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", url, res.Status)
		}
		return json.NewDecoder(res.Body).Decode(v)
	}
	var info struct {
		SHA     string `json:"sha"`
		Private bool   `json:"private"`
		Gated   any    `json:"gated"`
	}
	if err := get(API+repo+"/revision/"+revision, &info); err != nil {
		return Pin{}, fmt.Errorf("reading %s @ %s: %w (is the repo public?)", repo, revision, err)
	}
	if info.Private {
		return Pin{}, fmt.Errorf("%s is private: users could not download it; make it public first", repo)
	}
	if g, ok := info.Gated.(bool); (ok && g) || (!ok && info.Gated != nil) {
		return Pin{}, fmt.Errorf("%s is gated: downloads need a login; turn gating off", repo)
	}
	var tree []struct {
		Path string `json:"path"`
		LFS  *struct {
			OID  string `json:"oid"`
			Size int64  `json:"size"`
		} `json:"lfs"`
	}
	if err := get(API+repo+"/tree/"+info.SHA, &tree); err != nil {
		return Pin{}, err
	}
	for _, f := range tree {
		if f.Path == file {
			if f.LFS == nil || len(f.LFS.OID) != 64 {
				return Pin{}, fmt.Errorf("%s is not stored with LFS, so the hub reports no SHA-256 for it", file)
			}
			return Pin{Repo: repo, Revision: info.SHA, File: file, SHA256: f.LFS.OID, Bytes: f.LFS.Size}, nil
		}
	}
	return Pin{}, fmt.Errorf("%s has no %s at %s", repo, file, info.SHA)
}

// writeArtifacts rewrites the model constants in artifacts.go.
func writeArtifacts(path string, p Pin, ram int64) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	src := string(b)
	set := func(name, value string) error {
		re := regexp.MustCompile(`(?m)^(\s*` + name + `\s*=\s*).*$`)
		if !re.MatchString(src) {
			return fmt.Errorf("%s: no %s constant", path, name)
		}
		// A function, not a template: the value is written exactly as given.
		src = re.ReplaceAllStringFunc(src, func(line string) string { return re.FindStringSubmatch(line)[1] + value })
		return nil
	}
	for _, kv := range [][2]string{
		{"ModelRepo", strconv.Quote(p.Repo)},
		{"ModelRevision", strconv.Quote(p.Revision)},
		{"ModelFileName", strconv.Quote(p.File)},
		{"ModelDownloadBytes", strconv.FormatInt(p.Bytes, 10)},
		{"ModelSHA256", strconv.Quote(p.SHA256)},
	} {
		if err := set(kv[0], kv[1]); err != nil {
			return err
		}
	}
	if ram > 0 {
		if err := set("ModelRAMBytes", strconv.FormatInt(ram, 10)); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(src), 0o644)
}

// writeRegistry fills the hittable-0.8b entry of models.json.
func writeRegistry(path string, p Pin) error {
	reg, err := exam.LoadRegistry(path)
	if err != nil {
		return err
	}
	found := false
	for i, m := range reg.Models {
		if m.Name == "hittable-0.8b" {
			reg.Models[i].Repo, reg.Models[i].Revision, reg.Models[i].File = p.Repo, p.Revision, p.File
			reg.Models[i].Bytes, reg.Models[i].SHA256 = p.Bytes, p.SHA256
			reg.Models[i].Role, reg.Models[i].Notes = "current", "Published and pinned in the app (internal/llmhost/artifacts.go)."
			found = true
		}
	}
	if !found {
		reg.Models = append(reg.Models, exam.Model{Name: "hittable-0.8b", Role: "current", Label: "hittable 0.8B · Q4_K_M",
			Repo: p.Repo, Revision: p.Revision, File: p.File, Bytes: p.Bytes, SHA256: p.SHA256, License: "apache-2.0"})
	}
	b, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
