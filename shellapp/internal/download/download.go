// Package download fetches and unpacks pinned artifacts: a resumable,
// retrying, SHA-256-verified HTTP download, a safe zip/tar.gz extractor, and the
// two small platform probes installers need (free disk, process liveness). The
// Node.js runtime and VS Code extension installers share it so there is one
// download path to get right.
package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hittable/shellapp/internal/hithome"
)

var (
	// ErrUnsafeArchive means an archive entry tried to write outside the
	// destination directory.
	ErrUnsafeArchive = errors.New("download: archive entry escapes the destination")
	// ErrChecksum means a completed download did not match its pinned hash.
	ErrChecksum = errors.New("download: checksum mismatch")
)

// Progress reports download progress. label names the artifact being fetched
// (and says so when a retry is under way); done and total are bytes.
type Progress func(label string, done, total int64)

// Verified fetches url into ~/.hittable/tmp/<file>.part, resuming a previous
// partial download and retrying transient failures, and returns the path of
// the verified file. size 0 skips the size check; sum is the hex SHA-256.
func Verified(ctx context.Context, label, url, file string, size int64, sum string, p Progress) (string, error) {
	f := &fetcher{client: &http.Client{}}
	return f.fetch(ctx, artifact{label: label, url: url, file: file, bytes: size, sum: sum}, p)
}

// artifact is one pinned file to download.
type artifact struct {
	label string
	url   string
	file  string
	bytes int64
	sum   string
}

// fetcher holds the knobs the tests turn: the client, and the retry policy.
type fetcher struct {
	client   *http.Client
	attempts int                                                 // 0 means maxDownloadAttempts
	backoff  func(attempt int, hint time.Duration) time.Duration // nil means defaultBackoff
}

const partSuffix = ".part"

// fetch downloads an artifact into tmp/, verifies it, and returns the path of
// the verified file. A mismatch deletes the file and refuses: installing
// executable code unverified is not a trade-off worth making.
func (in *fetcher) fetch(ctx context.Context, a artifact, p Progress) (string, error) {
	part := filepath.Join(hithome.Tmp(), a.file+partSuffix)

	if err := in.download(ctx, a, part, p); err != nil {
		return "", err
	}
	if a.bytes > 0 {
		fi, err := os.Stat(part)
		if err != nil {
			return "", err
		}
		if fi.Size() != a.bytes {
			_ = os.Remove(part)
			return "", fmt.Errorf("download: %s is %d bytes, expected %d", a.file, fi.Size(), a.bytes)
		}
	}

	// Hash by re-reading the completed file rather than incrementally as bytes
	// arrive: incremental hash state does not survive a resume, and re-reading
	// off an SSD costs a couple of seconds against a download measured in
	// minutes. Correctness over cleverness.
	sum, err := sha256File(part)
	if err != nil {
		return "", err
	}
	if sum != a.sum {
		_ = os.Remove(part)
		return "", fmt.Errorf("%w: %s\n  expected %s\n  got      %s", ErrChecksum, a.file, a.sum, sum)
	}
	return part, nil
}

// Retry policy for the transfer. A large download over a real network will hit
// a dropped connection, an exhausted ephemeral port or a CDN hiccup sooner or
// later, and making the user be the retry loop for that is not acceptable.
const (
	maxDownloadAttempts = 5
	baseBackoff         = time.Second
	maxBackoff          = 30 * time.Second
)

// transferError marks an attempt that failed, and whether trying again could
// plausibly help. A 404 or a bad checksum cannot be fixed by waiting; a reset
// connection or a 503 usually can.
type transferError struct {
	err        error
	retryable  bool
	retryAfter time.Duration // from Retry-After, when the server sent one
}

func (e *transferError) Error() string { return e.err.Error() }
func (e *transferError) Unwrap() error { return e.err }

// download writes the artifact to part, resuming from whatever is already
// there and retrying transient failures with bounded exponential backoff.
//
// Every attempt re-stats the .part and re-issues Range from its current size,
// so a failure costs only the bytes still outstanding rather than all of them.
// Giving up keeps the .part, so a later rerun picks up where this left off.
func (in *fetcher) download(ctx context.Context, a artifact, part string, p Progress) error {
	attempts := in.attempts
	if attempts <= 0 {
		attempts = maxDownloadAttempts
	}
	wait := in.backoff
	if wait == nil {
		wait = defaultBackoff
	}

	var last error
	for attempt := 1; ; attempt++ {
		err := in.downloadOnce(ctx, a, part, p)
		if err == nil {
			return nil
		}
		// The user pressing ctrl-c is not a transient failure.
		if ctx.Err() != nil {
			return ctx.Err()
		}

		var te *transferError
		if !errors.As(err, &te) || !te.retryable {
			return err
		}
		last = err
		if attempt >= attempts {
			break
		}

		// Tell the caller what is happening. A stalled-looking bar for thirty
		// seconds is indistinguishable from a hang.
		report(p, fmt.Sprintf("%s · retrying %d/%d", a.label, attempt+1, attempts), partSize(part), a.bytes)

		select {
		case <-time.After(wait(attempt, te.retryAfter)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return fmt.Errorf("download: %s: gave up after %d attempts (%d of %d bytes fetched, rerun to resume): %w",
		a.file, attempts, partSize(part), a.bytes, last)
}

// defaultBackoff doubles each attempt up to a ceiling, with jitter over the top
// half of the interval so concurrent clients do not synchronise into a retry
// storm against the same origin. A server's own Retry-After always wins.
func defaultBackoff(attempt int, hint time.Duration) time.Duration {
	if hint > 0 {
		return min(hint, maxBackoff)
	}
	d := min(baseBackoff<<(attempt-1), maxBackoff)
	return d/2 + time.Duration(rand.Float64()*float64(d/2))
}

func partSize(part string) int64 {
	fi, err := os.Stat(part)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// retryAfter reads the header of the same name, which is either a count of
// seconds or an HTTP date.
func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(v); err == nil {
		if d := time.Until(when); d > 0 {
			return d
		}
	}
	return 0
}

// downloadOnce is a single transfer attempt.
func (in *fetcher) downloadOnce(ctx context.Context, a artifact, part string, p Progress) error {
	var have int64
	if fi, err := os.Stat(part); err == nil && !fi.IsDir() {
		have = fi.Size()
		switch {
		case a.bytes > 0 && have == a.bytes:
			// Already complete from a previous run; the caller hashes it.
			report(p, a.label, have, a.bytes)
			return nil
		case a.bytes > 0 && have > a.bytes:
			have = 0 // longer than the artifact: it is not a prefix of it
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := in.client.Do(req)
	if err != nil {
		// Anything that failed at the transport — refused, reset, no ephemeral
		// port, DNS blip — is exactly what retrying is for.
		return &transferError{
			err:       fmt.Errorf("download: %s: %w", a.file, err),
			retryable: true,
		}
	}
	defer resp.Body.Close()

	flag := os.O_CREATE | os.O_WRONLY
	switch {
	case resp.StatusCode == http.StatusPartialContent:
		flag |= os.O_APPEND
	case resp.StatusCode == http.StatusOK:
		// The server ignored Range and is sending the whole thing from byte
		// zero. Appending that to a partial file would produce a corrupt
		// artifact that only the hash would catch, so start over.
		have = 0
		flag |= os.O_TRUNC
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		// The .part is at or past the end of the resource, so it is not a
		// prefix of it. Discard it and let the next attempt start clean.
		_ = os.Remove(part)
		return &transferError{
			err:       fmt.Errorf("download: %s: %s", a.file, resp.Status),
			retryable: true,
		}
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return &transferError{
			err:        fmt.Errorf("download: %s: %s", a.file, resp.Status),
			retryable:  true,
			retryAfter: retryAfter(resp.Header),
		}
	default:
		// Any other 4xx is about the request, not the network. Retrying it
		// would just be five identical failures and a minute of the user's
		// time.
		return fmt.Errorf("download: %s: %s", a.file, resp.Status)
	}

	total := a.bytes
	if total <= 0 && resp.ContentLength > 0 {
		total = have + resp.ContentLength
	}

	f, err := os.OpenFile(part, flag, 0o644)
	if err != nil {
		return err
	}
	pw := &progressWriter{w: f, label: a.label, done: have, total: total, report: p}
	_, copyErr := io.Copy(pw, resp.Body)
	pw.flush()
	syncErr := f.Sync()
	closeErr := f.Close()

	switch {
	case copyErr != nil:
		if ctx.Err() != nil {
			return ctx.Err() // interrupted: the .part stays and resumes
		}
		// A body that stopped early — reset connection, unexpected EOF — keeps
		// whatever did arrive, so the next attempt resumes from there rather
		// than starting over.
		return &transferError{
			err:       fmt.Errorf("download: %s: %w", a.file, copyErr),
			retryable: true,
		}
	case syncErr != nil:
		return syncErr
	default:
		return closeErr
	}
}

func report(p Progress, label string, done, total int64) {
	if p != nil {
		p(label, done, total)
	}
}

// progressWriter throttles callbacks. A large download is many thousands of
// 16KB writes; the caller is drawing a terminal bar and does not want them all.
type progressWriter struct {
	w      io.Writer
	label  string
	done   int64
	total  int64
	report Progress
	last   time.Time
	sent   bool
}

const progressInterval = 100 * time.Millisecond

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	if !p.sent || time.Since(p.last) >= progressInterval {
		p.last, p.sent = time.Now(), true
		report(p.report, p.label, p.done, p.total)
	}
	return n, err
}

// flush emits the final position, so a bar always lands on its total rather
// than stopping at whatever the last throttled tick happened to be.
func (p *progressWriter) flush() { report(p.report, p.label, p.done, p.total) }

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
