package download

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hittable/shellapp/internal/hithome"
)

// Every test here points HITTABLE_HOME at a temp directory and every byte comes
// from an httptest origin. Nothing touches the network or writes outside
// t.TempDir().

func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(hithome.EnvHome, dir)
	if err := hithome.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func sum256(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// --- test origin ------------------------------------------------------------

// origin serves fixed bodies, honours Range the way GitHub and Open VSX do, and
// can be told to ignore Range so the 200-instead-of-206 path is reachable.
type origin struct {
	srv *httptest.Server

	mu      sync.Mutex
	files   map[string][]byte
	noRange map[string]bool
	ranges  map[string][]string
	hits    map[string]int
	fail    map[string]*failPlan
}

// failPlan scripts the first few attempts at a path to fail, so the retry loop
// is exercised against something that behaves like a flaky network.
type failPlan struct {
	remaining  int
	status     int    // 0 means abort the connection mid-body instead
	afterBytes int    // bytes to deliver before aborting
	retryAfter string // Retry-After header, when status is set
}

func newOrigin(t *testing.T, files map[string][]byte) *origin {
	t.Helper()
	o := &origin{
		files:   files,
		noRange: map[string]bool{},
		ranges:  map[string][]string{},
		hits:    map[string]int{},
		fail:    map[string]*failPlan{},
	}
	o.srv = httptest.NewServer(http.HandlerFunc(o.serve))
	t.Cleanup(o.srv.Close)
	return o
}

func (o *origin) serve(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	body, ok := o.files[r.URL.Path]
	o.hits[r.URL.Path]++
	rh := r.Header.Get("Range")
	if rh != "" {
		o.ranges[r.URL.Path] = append(o.ranges[r.URL.Path], rh)
	}
	noRange := o.noRange[r.URL.Path]
	var plan failPlan
	failing := false
	if fp := o.fail[r.URL.Path]; fp != nil && fp.remaining > 0 {
		fp.remaining--
		plan, failing = *fp, true
	}
	o.mu.Unlock()

	if !ok {
		http.NotFound(w, r)
		return
	}
	if failing && plan.status != 0 {
		if plan.retryAfter != "" {
			w.Header().Set("Retry-After", plan.retryAfter)
		}
		w.WriteHeader(plan.status)
		return
	}

	start := 0
	if rh != "" && !noRange {
		if _, err := fmt.Sscanf(rh, "bytes=%d-", &start); err != nil || start > len(body) {
			start = 0
		}
	}
	if start > 0 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-start))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
	}

	const chunk = 16 << 10
	rest := body[start:]
	if failing {
		// Deliver a prefix, then drop the connection the way a real reset does.
		n := min(plan.afterBytes, len(rest))
		_, _ = w.Write(rest[:n])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic(http.ErrAbortHandler)
	}
	for len(rest) > 0 {
		n := min(chunk, len(rest))
		if _, err := w.Write(rest[:n]); err != nil {
			return
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		rest = rest[n:]
	}
}

func (o *origin) hitCount(path string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.hits[path]
}

func (o *origin) rangeHeaders(path string) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.ranges[path]...)
}

func (o *origin) failAfter(path string, n, afterBytes int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.fail[path] = &failPlan{remaining: n, afterBytes: afterBytes}
}

func (o *origin) failStatus(path string, n, status int, retryAfter string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.fail[path] = &failPlan{remaining: n, status: status, retryAfter: retryAfter}
}

// --- fetcher under test -----------------------------------------------------

const blobPath = "/blob.bin"

type fixture struct {
	f    *fetcher
	o    *origin
	a    artifact
	body []byte
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home(t)
	// Big enough that it cannot arrive in a single read, so a download in
	// progress is genuinely observable.
	body := bytes.Repeat([]byte("pretend payload; "), 12000)
	o := newOrigin(t, map[string][]byte{blobPath: body})
	return &fixture{
		o:    o,
		body: body,
		a: artifact{label: "blob", url: o.srv.URL + blobPath, file: "blob.bin",
			bytes: int64(len(body)), sum: sum256(body)},
		f: &fetcher{
			client:  o.srv.Client(),
			backoff: func(int, time.Duration) time.Duration { return 0 },
		},
	}
}

func (x *fixture) run(ctx context.Context, p Progress) (string, error) {
	return x.f.fetch(ctx, x.a, p)
}

func (x *fixture) part() string { return filepath.Join(hithome.Tmp(), x.a.file+partSuffix) }

func TestFetchVerifiesAndReturnsThePart(t *testing.T) {
	x := newFixture(t)
	got, err := x.run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(got); !bytes.Equal(b, x.body) {
		t.Fatal("downloaded content does not match")
	}
}

func TestVerifiedUsesTheDefaultClient(t *testing.T) {
	x := newFixture(t)
	got, err := Verified(context.Background(), "blob", x.a.url, x.a.file, x.a.bytes, x.a.sum, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(got); !bytes.Equal(b, x.body) {
		t.Fatal("downloaded content does not match")
	}
}

func TestChecksumMismatchIsRefusedAndNotRetried(t *testing.T) {
	x := newFixture(t)
	x.a.sum = strings.Repeat("a", 64)
	_, err := x.run(context.Background(), nil)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v, want ErrChecksum", err)
	}
	if !strings.Contains(err.Error(), "expected") || !strings.Contains(err.Error(), "got") {
		t.Errorf("error does not report expected vs actual: %v", err)
	}
	if _, statErr := os.Stat(x.part()); statErr == nil {
		t.Error("the unverified download was kept")
	}
	if n := x.o.hitCount(blobPath); n != 1 {
		t.Errorf("a checksum mismatch was downloaded %d times, want exactly 1", n)
	}
}

func TestDownloadResumesFromPart(t *testing.T) {
	x := newFixture(t)
	const prefix = 20
	if err := os.WriteFile(x.part(), x.body[:prefix], 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := x.run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := x.o.rangeHeaders(blobPath); len(r) != 1 || r[0] != fmt.Sprintf("bytes=%d-", prefix) {
		t.Fatalf("Range headers = %v, want one bytes=%d-", r, prefix)
	}
	if b, _ := os.ReadFile(got); !bytes.Equal(b, x.body) {
		t.Fatal("resumed content does not match")
	}
}

func TestDownloadRestartsWhenServerIgnoresRange(t *testing.T) {
	x := newFixture(t)
	x.o.mu.Lock()
	x.o.noRange[blobPath] = true
	x.o.mu.Unlock()
	// Deliberately wrong bytes: appending a 200 response to these would produce
	// a file only the hash could catch. Truncating is what must happen.
	if err := os.WriteFile(x.part(), []byte("XXXXXXXXXXXXXXXXXXXX"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := x.run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(got); !bytes.Equal(b, x.body) {
		t.Fatal("content does not match")
	}
}

func TestProgressReachesTotal(t *testing.T) {
	x := newFixture(t)
	var last [2]int64
	if _, err := x.run(context.Background(), func(_ string, done, total int64) { last = [2]int64{done, total} }); err != nil {
		t.Fatal(err)
	}
	if last[0] != last[1] || last[1] == 0 {
		t.Errorf("finished at %d/%d", last[0], last[1])
	}
}

func TestDownloadRetriesAndAccumulatesBytes(t *testing.T) {
	x := newFixture(t)
	const chunkPerAttempt = 40000
	x.o.failAfter(blobPath, 2, chunkPerAttempt)

	var retries []string
	got, err := x.run(context.Background(), func(label string, _, _ int64) {
		if strings.Contains(label, "retrying") {
			retries = append(retries, label)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	// Each attempt resumes where the last one died, so the Range offsets climb.
	want := []string{fmt.Sprintf("bytes=%d-", chunkPerAttempt), fmt.Sprintf("bytes=%d-", chunkPerAttempt*2)}
	if r := x.o.rangeHeaders(blobPath); fmt.Sprint(r) != fmt.Sprint(want) {
		t.Fatalf("Range headers = %v, want %v", r, want)
	}
	if b, _ := os.ReadFile(got); !bytes.Equal(b, x.body) {
		t.Error("the reassembled file does not match the original")
	}
	if len(retries) != 2 {
		t.Fatalf("Progress saw retry labels %v, want 2", retries)
	}
	for i, label := range retries {
		if !strings.Contains(label, fmt.Sprintf("%d/%d", i+2, maxDownloadAttempts)) {
			t.Errorf("retry label %q does not report attempt %d of the total", label, i+2)
		}
	}
}

func TestDownloadRetriesServerErrors(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		retryAfter string
		wantRetry  bool
	}{
		{"500", http.StatusInternalServerError, "", true},
		{"502", http.StatusBadGateway, "", true},
		{"503 with Retry-After", http.StatusServiceUnavailable, "1", true},
		{"429 with Retry-After", http.StatusTooManyRequests, "2", true},
		{"429 bare", http.StatusTooManyRequests, "", true},
		{"404", http.StatusNotFound, "", false},
		{"403", http.StatusForbidden, "", false},
		{"401", http.StatusUnauthorized, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := newFixture(t)
			var hints []time.Duration
			x.f.backoff = func(_ int, hint time.Duration) time.Duration {
				hints = append(hints, hint)
				return 0
			}
			x.o.failStatus(blobPath, 1, tt.status, tt.retryAfter)

			_, err := x.run(context.Background(), nil)
			if tt.wantRetry {
				if err != nil {
					t.Fatalf("a retryable %d was not retried: %v", tt.status, err)
				}
				if tt.retryAfter != "" && (len(hints) != 1 || hints[0] <= 0) {
					t.Errorf("Retry-After %q produced hints %v, want one positive duration", tt.retryAfter, hints)
				}
				return
			}
			if err == nil {
				t.Fatalf("a %d was treated as retryable and eventually succeeded", tt.status)
			}
			if n := x.o.hitCount(blobPath); n != 1 {
				t.Errorf("a %d was requested %d times, want exactly 1", tt.status, n)
			}
		})
	}
}

func TestDownloadGivesUpButKeepsTheProgress(t *testing.T) {
	x := newFixture(t)
	const chunkPerAttempt = 10000
	x.f.attempts = 3
	x.o.failAfter(blobPath, 99, chunkPerAttempt) // never succeeds

	_, err := x.run(context.Background(), nil)
	if err == nil {
		t.Fatal("fetch succeeded against an origin that always fails")
	}
	if n := x.o.hitCount(blobPath); n != 3 {
		t.Errorf("made %d attempts, want the configured 3", n)
	}
	if !strings.Contains(err.Error(), "resume") {
		t.Errorf("err = %v, want it to say a rerun resumes", err)
	}
	fi, statErr := os.Stat(x.part())
	if statErr != nil {
		t.Fatalf("the partial download was discarded: %v", statErr)
	}
	if fi.Size() != chunkPerAttempt*3 {
		t.Errorf(".part is %d bytes, want %d", fi.Size(), chunkPerAttempt*3)
	}

	// A rerun against a healthy origin finishes the job.
	x.o.mu.Lock()
	x.o.fail[blobPath] = nil
	x.o.mu.Unlock()
	got, err := x.run(context.Background(), nil)
	if err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if b, _ := os.ReadFile(got); !bytes.Equal(b, x.body) {
		t.Error("the resumed file does not match the original")
	}
}

func TestCancelDuringTransferStopsImmediately(t *testing.T) {
	x := newFixture(t)
	x.o.failAfter(blobPath, 99, 1000)
	x.f.backoff = func(int, time.Duration) time.Duration { return time.Hour }

	ctx, cancel := context.WithCancel(context.Background())
	var once sync.Once
	_, err := x.run(ctx, func(label string, _, _ int64) {
		if label == "blob" {
			once.Do(cancel)
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n := x.o.hitCount(blobPath); n > 1 {
		t.Errorf("a cancelled download was retried %d times", n)
	}
}

func TestCancelDuringBackoffStopsImmediately(t *testing.T) {
	x := newFixture(t)
	x.o.failAfter(blobPath, 99, 1000)
	// Long enough that a missing ctx guard shows up as a hung test.
	x.f.backoff = func(int, time.Duration) time.Duration { return time.Hour }

	ctx, cancel := context.WithCancel(context.Background())
	var once sync.Once
	done := make(chan error, 1)
	go func() {
		_, err := x.run(ctx, func(label string, _, _ int64) {
			if strings.Contains(label, "retrying") {
				once.Do(cancel)
			}
		})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("cancelling during the backoff did not interrupt it")
	}
}

func TestDefaultBackoff(t *testing.T) {
	for attempt, want := range map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second} {
		for i := 0; i < 50; i++ {
			got := defaultBackoff(attempt, 0)
			if got < want/2 || got > want {
				t.Fatalf("defaultBackoff(%d) = %v, want within [%v, %v]", attempt, got, want/2, want)
			}
		}
	}
	if got := defaultBackoff(20, 0); got > maxBackoff {
		t.Errorf("defaultBackoff(20) = %v, want capped at %v", got, maxBackoff)
	}
	if got := defaultBackoff(1, 5*time.Second); got != 5*time.Second {
		t.Errorf("defaultBackoff with a Retry-After hint = %v, want 5s", got)
	}
	if got := defaultBackoff(1, time.Hour); got != maxBackoff {
		t.Errorf("a Retry-After of an hour = %v, want it capped at %v", got, maxBackoff)
	}
}

func TestRetryAfterHeader(t *testing.T) {
	tests := []struct {
		value string
		want  time.Duration
	}{
		{"", 0},
		{"2", 2 * time.Second},
		{"0", 0},
		{"  7 ", 7 * time.Second},
		{"-1", 0},
		{"garbage", 0},
		{time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat), 0},
	}
	for _, tt := range tests {
		h := http.Header{}
		if tt.value != "" {
			h.Set("Retry-After", tt.value)
		}
		if got := retryAfter(h); got != tt.want {
			t.Errorf("retryAfter(%q) = %v, want %v", tt.value, got, tt.want)
		}
	}
	h := http.Header{}
	h.Set("Retry-After", time.Now().Add(30*time.Second).UTC().Format(http.TimeFormat))
	if got := retryAfter(h); got <= 0 || got > 31*time.Second {
		t.Errorf("retryAfter(future date) = %v, want ~30s", got)
	}
}

// --- archives ---------------------------------------------------------------

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range sortedKeys(files) {
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range sortedKeys(files) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestExtractArchiveUnpacksBothFormats(t *testing.T) {
	files := map[string]string{"pkg/bin/node": "#!/bin/sh\n", "pkg/README.md": "docs"}
	for kind, body := range map[string][]byte{"tar.gz": tarGz(t, files), "zip": zipArchive(t, files)} {
		t.Run(kind, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "a."+kind)
			if err := os.WriteFile(src, body, 0o644); err != nil {
				t.Fatal(err)
			}
			dest := t.TempDir()
			if err := ExtractArchive(kind, src, dest); err != nil {
				t.Fatal(err)
			}
			for name, want := range files {
				if got, _ := os.ReadFile(filepath.Join(dest, filepath.FromSlash(name))); string(got) != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if kind == "tar.gz" && runtime.GOOS != "windows" {
				if fi, err := os.Stat(filepath.Join(dest, "pkg", "bin", "node")); err != nil || fi.Mode().Perm()&0o100 == 0 {
					t.Errorf("the archive's executable bit was not kept: %v", fi.Mode())
				}
			}
		})
	}
}

func TestExtractRejectsPathEscapes(t *testing.T) {
	dir := t.TempDir()
	escapes := map[string]string{
		"../../evil":            "pwned",
		"build/bin/../../../up": "pwned",
	}
	for name, body := range escapes {
		t.Run("tar "+name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "a.tar.gz")
			if err := os.WriteFile(src, tarGz(t, map[string]string{name: body}), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := ExtractArchive("tar.gz", src, dir); !errors.Is(err, ErrUnsafeArchive) {
				t.Fatalf("err = %v, want ErrUnsafeArchive", err)
			}
		})
		t.Run("zip "+name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "a.zip")
			if err := os.WriteFile(src, zipArchive(t, map[string]string{name: body}), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := ExtractArchive("zip", src, dir); !errors.Is(err, ErrUnsafeArchive) {
				t.Fatalf("err = %v, want ErrUnsafeArchive", err)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil")); err == nil {
		t.Fatal("an entry escaped the destination")
	}
}

func TestSafePath(t *testing.T) {
	dest := filepath.FromSlash("/dest")
	tests := []struct {
		name string
		ok   bool
	}{
		{"node", true},
		{"build/bin/node", true},
		{"./build/bin/node", true},
		{"build/bin/", true},
		{"../evil", false},
		{"build/../../evil", false},
		{"/etc/passwd", false},
		{"", false},
		{".", false},
		{"..", false},
	}
	for _, tt := range tests {
		got, err := safePath(dest, tt.name)
		if (err == nil) != tt.ok {
			t.Errorf("safePath(%q) err = %v, want ok=%v", tt.name, err, tt.ok)
			continue
		}
		if tt.ok && !strings.HasPrefix(got, dest) {
			t.Errorf("safePath(%q) = %q, outside %q", tt.name, got, dest)
		}
	}
}

func TestLinkStaysInside(t *testing.T) {
	tests := []struct {
		entry, link string
		ok          bool
	}{
		{"build/bin/libx.so", "libx.so.1", true},
		{"build/bin/libx.so", "../lib/libx.so.1", true},
		{"build/bin/libx.so", "../../../etc/passwd", false},
		{"libx.so", "../outside", false},
		{"build/bin/x", "/etc/passwd", false},
		{"build/bin/x", "", false},
	}
	for _, tt := range tests {
		if got := linkStaysInside(tt.entry, tt.link); got != tt.ok {
			t.Errorf("linkStaysInside(%q, %q) = %v, want %v", tt.entry, tt.link, got, tt.ok)
		}
	}
}

// --- platform ---------------------------------------------------------------

func TestFreeDiskIsMeasuredNotAssumed(t *testing.T) {
	dir := t.TempDir()
	got := FreeDisk(dir)
	if (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && got <= 0 {
		t.Fatalf("FreeDisk(%q) = %d, want a real measurement", dir, got)
	}
	// The target often does not exist yet, so the measurement walks up to
	// something that does. Compared loosely: free space moves between calls.
	deep := FreeDisk(filepath.Join(dir, "not", "created", "yet"))
	if (deep > 0) != (got > 0) {
		t.Errorf("FreeDisk of a missing subdirectory = %d, but of its parent = %d", deep, got)
	}
	if got > 0 && (deep < got/2 || deep > got*2) {
		t.Errorf("FreeDisk of a missing subdirectory = %d, not plausibly the same filesystem as %d", deep, got)
	}
}

func TestNearestExisting(t *testing.T) {
	dir := t.TempDir()
	for _, in := range []string{dir, filepath.Join(dir, "a", "b", "c")} {
		if got := nearestExisting(in); got != dir {
			t.Errorf("nearestExisting(%q) = %q, want %q", in, got, dir)
		}
	}
}

func TestProcessAlive(t *testing.T) {
	if !ProcessAlive(os.Getpid()) {
		t.Error("ProcessAlive says this process is not running")
	}
	for _, pid := range []int{0, -1, -12345} {
		if ProcessAlive(pid) {
			t.Errorf("ProcessAlive(%d) = true", pid)
		}
	}
	if ProcessAlive(0x7FFFFFF) && runtime.GOOS != "windows" {
		t.Error("ProcessAlive claims an unused pid is running")
	}
}
