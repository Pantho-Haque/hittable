package screens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/hittable/shellapp/internal/document"
	"github.com/hittable/shellapp/internal/hitfile"
)

// reloadEnv picks up external edits to env.json and env.local.json unless
// env.json is open in-app (then EnvData is already the freshest copy).
func (m *MainScreen) reloadEnv() {
	if m.Store.Get(m.EnvPath) != nil {
		return
	}
	if _, err := os.Stat(m.EnvPath); err != nil {
		return
	}
	m.EnvData = hitfile.LoadEnv(m.EnvPath)
	// An open env.local.json may hold edits (or captured values) the write
	// queue has not flushed yet; the in-app copy is the fresher one.
	if doc := m.Store.Get(filepath.Join(filepath.Dir(m.EnvPath), hitfile.LocalEnvFile)); doc != nil {
		var local map[string]string
		if json.Unmarshal([]byte(doc.GetContent()), &local) == nil {
			for k, v := range local {
				m.EnvData[k] = v
			}
		}
	}
}

func (m *MainScreen) sendRequestAsync() tea.Cmd {
	h := m.currentHit()
	if h == nil {
		return nil
	}
	if strings.TrimSpace(h.URL) == "" {
		m.StatusBar = "URL is empty"
		return nil
	}
	if m.Sending || prog.Load() == nil {
		return nil
	}
	m.reloadEnv()
	// An environment marked production (HITTABLE_PRODUCTION, shared with the
	// web app) asks before anything that changes state: the first ctrl+r arms,
	// a second one within a few seconds sends.
	if hitfile.NeedsConfirmation(h.Method, m.EnvData) && time.Now().After(m.prodArmed) {
		m.prodArmed = time.Now().Add(prodConfirmWindow)
		host := hitfile.Resolve(h, m.EnvData).URL
		if u, err := url.Parse(host); err == nil && u.Host != "" {
			host = u.Host
		}
		m.StatusBar = fmt.Sprintf("PRODUCTION — press ctrl+r again to send %s to %s", h.Method, host)
		return nil
	}
	m.prodArmed = time.Time{}
	m.Sending = true
	path := m.ActiveFile
	envSnap := make(map[string]string, len(m.EnvData))
	for k, v := range m.EnvData {
		envSnap[k] = v
	}
	req := *h
	req.Response = nil
	m.unknownVars = hitfile.UnknownVars(&req, envSnap)
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelSend = cancel
	m.StatusBar = "Sending… · esc cancels"

	go func() {
		result, err := hitfile.ExecuteAndCaptureContext(ctx, &req, envSnap, filepath.Dir(path))
		send(responseMsg{path: path, result: result, err: err, capture: req.Capture})
	}()
	return m.Spinner.Tick
}

// prodConfirmWindow is how long a production send waits for its second ctrl+r.
const prodConfirmWindow = 4 * time.Second

// cancelRequest aborts the request in flight; its responseMsg then arrives
// with context.Canceled. Reports whether there was one to cancel.
func (m *MainScreen) cancelRequest() bool {
	if !m.Sending || m.cancelSend == nil {
		return false
	}
	m.cancelSend()
	return true
}

// unknownNote names the variables env.json does not define, which went out
// as literal <<KEY>> text.
func unknownNote(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	return " · unknown <<" + strings.Join(keys, ">>, <<") + ">> sent as written"
}

// bodyText renders a response payload for display: JSON is indented,
// plain strings (HTML, text) are shown verbatim.
func bodyText(data interface{}) string {
	if s, ok := data.(string); ok {
		return s
	}
	if data == nil {
		return ""
	}
	b, _ := json.MarshalIndent(data, "", "  ")
	return string(b)
}

func (m *MainScreen) handleResponseMsg(msg responseMsg) {
	m.Sending = false
	if m.cancelSend != nil {
		m.cancelSend() // releases the context either way
		m.cancelSend = nil
	}
	note := unknownNote(m.unknownVars)
	m.unknownVars = nil
	if errors.Is(msg.err, context.Canceled) {
		m.StatusBar = "Request cancelled"
		return
	}
	if msg.err != nil {
		m.StatusBar = "Request failed: " + msg.err.Error() + note
		return
	}
	note += m.applyCapture(msg.capture, msg.result)
	if msg.result == nil || msg.path != m.ActiveFile {
		return
	}
	m.Response.SetResponse(
		msg.result.Status, msg.result.StatusText,
		msg.result.DurationMs, msg.result.SizeBytes,
		msg.result.Ok, bodyText(msg.result.Data),
	)
	m.Response.SetHeaders(msg.result.Headers)
	m.StatusBar = fmt.Sprintf("%d %s in %dms", msg.result.Status, msg.result.StatusText, msg.result.DurationMs) + note
	doc := m.Store.Get(m.ActiveFile)
	if doc == nil || doc.Kind != document.KindHit {
		return
	}
	if h, ok := doc.HitContent.(*hitfile.HitFile); ok {
		h.Response = msg.result
		if m.ViewMode == ViewText {
			m.TextEd.SetContent(m.ActiveFile, string(hitfile.Marshal(h)))
		}
	}
	m.saveAndEnqueue()
}

// loadHitIntoRunner fills the Runner widgets from h (raw values; <<KEY>>
// templates are resolved only at send time).
func (m *MainScreen) loadHitIntoRunner(h *hitfile.HitFile) {
	m.URLBar.SetContent(h.Method, h.URL)
	m.Params.SetContent(h.Params)
	m.Headers.SetContent(h.Headers)
	m.Body.SetContent(h.Body)
	m.Capture.SetContent(h.Capture)
	if h.Response != nil {
		m.Response.SetResponse(h.Response.Status, h.Response.StatusText,
			h.Response.DurationMs, h.Response.SizeBytes, h.Response.Ok, bodyText(h.Response.Data))
		m.Response.SetHeaders(h.Response.Headers)
	} else {
		m.Response.SetResponse(0, "", 0, 0, false, "")
	}
}

func (m *MainScreen) toggleViewMode() {
	if m.ActiveFile == "" {
		return
	}
	doc := m.Store.Get(m.ActiveFile)
	if doc == nil || doc.Kind != document.KindHit {
		return
	}
	if m.ViewMode == ViewRunner {
		h := m.currentHit()
		if h == nil {
			return
		}
		doc.HitContent = h
		m.TextEd.SetContent(m.ActiveFile, string(hitfile.Marshal(h)))
		m.ViewMode = ViewText
		doc.ViewMode = document.ViewText
		m.Focus = FocusTextEditor
		m.focusCurrent()
	} else {
		var h hitfile.HitFile
		if err := json.Unmarshal([]byte(m.TextEd.GetContent()), &h); err != nil {
			m.StatusBar = "Invalid JSON — fix errors before switching to Runner"
			return
		}
		doc.HitContent = &h
		m.loadHitIntoRunner(&h)
		m.ViewMode = ViewRunner
		doc.ViewMode = document.ViewRunner
		m.Focus = FocusURLBar
		m.focusCurrent()
	}
	m.saveAndEnqueue()
}

// applyCapture saves what a 2xx response yields for the request's capture
// rules into env.local.json and the live variables, and returns the status
// line note. It runs even when the user has moved to another file: the
// rules belong to the request that was sent. An env.local.json open in the
// app is updated through its document, so the next autosave cannot undo it.
func (m *MainScreen) applyCapture(rules map[string]string, resp *hitfile.Response) string {
	cr := hitfile.ApplyCapture(rules, resp)
	warn := ""
	if len(cr.Warnings) > 0 {
		warn = " · capture " + cr.Warnings[0]
		if len(cr.Warnings) > 1 {
			warn += fmt.Sprintf(" (+%d more)", len(cr.Warnings)-1)
		}
	}
	if len(cr.Values) == 0 {
		return warn
	}
	if m.EnvPath == "" || !fileExists(m.EnvPath) {
		return " · capture: no hittable/env.json, so " + strings.Join(cr.Names(), ", ") + " was not saved"
	}
	local := filepath.Join(filepath.Dir(m.EnvPath), hitfile.LocalEnvFile)
	var err error
	if doc := m.Store.Get(local); doc != nil {
		err = m.mergeIntoOpenEnv(doc, cr.Values)
	} else {
		err = hitfile.MergeLocalEnv(m.EnvPath, cr.Values)
	}
	if err != nil {
		return " · capture: " + err.Error()
	}
	if m.EnvData == nil {
		m.EnvData = map[string]string{}
	}
	for k, v := range cr.Values { // env.local.json wins over env.json, so this is the layered result
		m.EnvData[k] = v
	}
	return " · captured " + strings.Join(cr.Names(), ", ") + warn
}

func (m *MainScreen) mergeIntoOpenEnv(doc *document.DocumentModel, values map[string]string) error {
	if err := hitfile.EnsureLocalEnvIgnored(filepath.Dir(doc.Path)); err != nil {
		return err
	}
	doc.Lock()
	out, err := hitfile.MergeEnvJSON([]byte(doc.Content), values)
	if err != nil {
		doc.Unlock()
		return err
	}
	content := string(out)
	doc.SetContent(content)
	gen := doc.IncGeneration()
	doc.SetLastFlushed(gen)
	doc.Unlock()
	m.WriteQueue.Update(doc.Path, content, gen)
	if m.ActiveFile == doc.Path {
		m.TextEd.SetContent(doc.Path, content)
	}
	return nil
}
