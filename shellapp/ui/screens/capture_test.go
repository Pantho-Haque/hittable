package screens

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/hittable/shellapp/internal/hitfile"
	"github.com/hittable/shellapp/ui/components/requesteditor"
)

// The Capture tab sits after Body: alt+4 opens it, and what it holds is
// written to the file's "capture" key next to the other fields.
func TestCaptureTabEditsTheFile(t *testing.T) {
	m, hd, _ := apiProject(t, func(w http.ResponseWriter, r *http.Request) {})
	hit := filepath.Join(hd, "login.hit")
	os.WriteFile(hit, []byte(`{"method":"POST","url":"<<BASE_URL>>/login","headers":{},"params":{},"body":"","response":null,"future":1}`), 0o644)
	m.openFileRaw(hit)

	alt(m, "4")
	if m.ActiveTab != requesteditor.TabCapture || m.Focus != FocusBody {
		t.Fatalf("alt+4: tab %v focus %v", m.ActiveTab, m.Focus)
	}
	if !strings.Contains(m.View(), "[Capture]") {
		t.Error("tab bar has no Capture tab")
	}
	if !strings.Contains(m.Capture.Hint, "header:Name") {
		t.Errorf("capture hint: %q", m.Capture.Hint)
	}
	runes(m, "x") // invalid JSON is flagged and the last good value kept
	if !m.Capture.InvalidJSON || !strings.Contains(m.View(), "[Capture ⚠]") {
		t.Error("invalid capture JSON not flagged")
	}
	m.Capture.SetContent(map[string]string{"TOKEN": "$.data.token"})
	m.saveAndEnqueue()
	m.WriteQueue.FlushNow()
	time.Sleep(100 * time.Millisecond)

	data, _ := os.ReadFile(hit)
	h, err := hitfile.Parse(data)
	if err != nil || h.Capture["TOKEN"] != "$.data.token" {
		t.Fatalf("capture not saved: %s", data)
	}
	if !strings.Contains(string(data), `"future": 1`) {
		t.Errorf("unknown key dropped by a Runner edit: %s", data)
	}

	// Text view shows it, and reopening the file loads it into the tab.
	m.toggleViewMode()
	if !strings.Contains(m.TextEd.GetContent(), `"capture"`) {
		t.Error("text view has no capture")
	}
	m.toggleViewMode()
	if got := m.Capture.GetContent(); got["TOKEN"] != "$.data.token" {
		t.Errorf("runner reload: %v", got)
	}
}

// Sending a request with capture rules saves the values to env.local.json
// and the next request uses them; a failed response changes nothing.
func TestCaptureAfterSend(t *testing.T) {
	var loginOK atomic.Bool
	loginOK.Store(true)
	var auth atomic.Value
	m, hd, _ := apiProject(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if !loginOK.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"data":{"token":"bad"}}`)
				return
			}
			io.WriteString(w, `{"data":{"token":"tok-123"}}`)
		case "/me":
			auth.Store(r.Header.Get("Authorization"))
		}
	})
	ch := withProgram(t)
	login := filepath.Join(hd, "login.hit")
	writeHit(t, login, hitfile.HitFile{Method: "POST", URL: "<<BASE_URL>>/login", Headers: map[string]string{}, Params: map[string]string{},
		Capture: map[string]string{"TOKEN": "$.data.token", "GONE": "$.nope"}})
	me := filepath.Join(hd, "me.hit")
	writeHit(t, me, hitfile.HitFile{Method: "GET", URL: "<<BASE_URL>>/me", Headers: map[string]string{"Authorization": "Bearer <<TOKEN>>"}, Params: map[string]string{}})

	m.openFileRaw(login)
	ctrl(m, tea.KeyCtrlR)
	awaitResponse(t, m, ch)
	if !strings.Contains(m.StatusBar, "captured TOKEN") || !strings.Contains(m.StatusBar, "capture GONE:") {
		t.Errorf("status: %q", m.StatusBar)
	}
	local, _ := os.ReadFile(filepath.Join(hd, "env.local.json"))
	if !strings.Contains(string(local), `"TOKEN": "tok-123"`) {
		t.Fatalf("env.local.json = %s", local)
	}

	m.openFileRaw(me)
	ctrl(m, tea.KeyCtrlR)
	awaitResponse(t, m, ch)
	if auth.Load() != "Bearer tok-123" {
		t.Errorf("next request sent %v", auth.Load())
	}

	loginOK.Store(false)
	m.openFileRaw(login)
	ctrl(m, tea.KeyCtrlR)
	awaitResponse(t, m, ch)
	if strings.Contains(m.StatusBar, "captured") {
		t.Errorf("captured from a 401: %q", m.StatusBar)
	}
	if b, _ := os.ReadFile(filepath.Join(hd, "env.local.json")); !strings.Contains(string(b), "tok-123") {
		t.Errorf("failed login replaced the token: %s", b)
	}
}

// With env.local.json open in the app, the captured value goes through its
// document: the editor shows it, and the next send uses it before the write
// queue has flushed.
func TestCaptureIntoOpenEnvLocal(t *testing.T) {
	var auth atomic.Value
	m, hd, _ := apiProject(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			io.WriteString(w, `{"token":"fresh-token"}`)
			return
		}
		auth.Store(r.Header.Get("Authorization"))
	})
	ch := withProgram(t)
	localPath := filepath.Join(hd, "env.local.json")
	os.WriteFile(localPath, []byte(`{"OTHER":"kept"}`), 0o600)
	m.openFileRaw(localPath)

	login := filepath.Join(hd, "login.hit")
	writeHit(t, login, hitfile.HitFile{Method: "POST", URL: "<<BASE_URL>>/login", Headers: map[string]string{}, Params: map[string]string{},
		Capture: map[string]string{"TOKEN": "$.token"}})
	me := filepath.Join(hd, "me.hit")
	writeHit(t, me, hitfile.HitFile{Method: "GET", URL: "<<BASE_URL>>/me", Headers: map[string]string{"Authorization": "<<TOKEN>>"}, Params: map[string]string{}})

	m.openFileRaw(login)
	ctrl(m, tea.KeyCtrlR)
	awaitResponse(t, m, ch)
	doc := m.Store.Get(localPath)
	if doc == nil || !strings.Contains(doc.GetContent(), `"TOKEN": "fresh-token"`) || !strings.Contains(doc.GetContent(), `"OTHER": "kept"`) {
		t.Fatalf("open env.local.json document not updated: %v", doc)
	}
	m.openFileRaw(me)
	ctrl(m, tea.KeyCtrlR) // before the write queue flushes
	awaitResponse(t, m, ch)
	if auth.Load() != "fresh-token" {
		t.Errorf("sent %v, want the captured value", auth.Load())
	}
	m.WriteQueue.FlushNow()
	time.Sleep(100 * time.Millisecond)
	if b, _ := os.ReadFile(localPath); !strings.Contains(string(b), "fresh-token") {
		t.Errorf("disk: %s", b)
	}
}
