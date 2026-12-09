package gitpanel

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/hittable/shellapp/internal/commitmsg"
	"github.com/hittable/shellapp/ui/components/texteditor"
	"github.com/hittable/shellapp/ui/theme"
)

// composePath is the virtual path the message buffer is filed under. It has
// no extension on purpose: Chroma then picks no lexer, so a commit message is
// never syntax-highlighted as whatever language it happens to resemble.
const composePath = "COMMIT_EDITMSG"

// typeAbbrev shortens a type for the narrow rungs of the picker's shrink
// ladder. The footer is a single truncated row, so the full list does not fit
// on a small terminal.
var typeAbbrev = map[string]string{
	"feat": "fea", "fix": "fix", "docs": "doc", "style": "sty",
	"refactor": "ref", "perf": "per", "test": "tes", "build": "bui",
	"ci": "ci", "chore": "cho", "revert": "rev",
}

// startCompose collects the staged changes and opens the type picker. It is
// the `c` key's entry point. Collecting is only git plumbing, so it stays on
// the UI goroutine.
func (p *Panel) startCompose() {
	if p.Repo == nil {
		return
	}
	d, err := commitmsg.Collect(p.Repo)
	if err != nil {
		p.Message = "commit: " + err.Error()
		return
	}
	if len(d.Files) == 0 {
		p.Message = "nothing staged"
		return
	}
	p.digest = d

	// A repo that does not use conventional commits should not have one
	// imposed on it: skip the picker and use rules with no type requirement,
	// so neither the draft nor the commit-time repair invents one. PlainRules
	// rather than a mutated DefaultRules — a Rules value whose fields are all
	// zero cannot be told apart from an unset one, and gets defaulted back.
	if !d.Convention {
		p.composeRules = commitmsg.PlainRules()
		p.openCompose("")
		return
	}
	p.composeRules = commitmsg.DefaultRules()
	if p.Repo != nil {
		// The repository's own commitlint.config: its type and scope
		// enums and header length, read rather than run.
		p.composeRules, _, _ = commitmsg.LoadRules(p.Repo.Dir)
	}
	p.composeType = commitmsg.InferType(d)
	if !contains(p.composeRules.Types, p.composeType) && len(p.composeRules.Types) > 0 {
		p.composeType = p.composeRules.Types[0]
	}
	p.prompt, p.promptTitle = promptType, "type"
}

// openCompose replaces the detail pane with the message editor, pre-filled
// with the draft: the text kept from the last esc, or a fresh heuristic one.
func (p *Panel) openCompose(typ string) {
	p.composeType = typ
	text := p.draft
	if text == "" {
		text = commitmsg.Generate(p.digest, commitmsg.Options{
			Type:  typ,
			Rules: p.composeRules,
		}).String()
	}
	ed := texteditor.New()
	ed.SetContent(composePath, text)
	ed.SetSize(p.Width-4, p.detailRows()-2)
	ed.Focus()
	p.MsgEditor, p.Composing = ed, true
	p.cursorToEnd()
}

// cursorToEnd puts the caret on the last line, where the user carries on
// typing the body.
func (p *Panel) cursorToEnd() {
	if p.MsgEditor == nil {
		return
	}
	p.MsgEditor.GotoLine(strings.Count(p.MsgEditor.GetContent(), "\n"))
}

// stopCompose leaves the message editor, keeping the text so the next c
// restores it.
func (p *Panel) stopCompose() {
	if p.MsgEditor != nil {
		p.draft = p.MsgEditor.GetContent()
	}
	p.Composing, p.MsgEditor, p.digest = false, nil, nil
}

// commitCompose validates the buffer and commits. Repair is mechanical and
// takes microseconds, so it runs inline; the commit itself goes through run,
// as every other mutation in the panel does.
func (p *Panel) commitCompose() {
	if p.MsgEditor == nil {
		return
	}
	text := strings.TrimSpace(p.MsgEditor.GetContent())
	if text == "" {
		p.Message = "empty commit message"
		return
	}
	if repaired, ok := commitmsg.Repair(text, p.composeRules, p.composeType); ok {
		text = repaired
	}
	p.Composing, p.MsgEditor, p.draft, p.digest = false, nil, "", nil
	p.committing = text // given back to the editor if a hook refuses the commit
	// Committing is not instant: pre-commit hooks run, and on a large index
	// git itself takes a moment. run() would do that on the UI goroutine with
	// the screen frozen and no indication anything is happening, so this goes
	// through async and gets the spinner every other slow operation gets.
	repo, msg := p.Repo, text
	p.async("commit", func() (string, error) { return "", repo.Commit(msg) })
}

// detailEditor is whichever editor currently owns the detail pane, or nil.
// Mouse events over that pane go to it rather than to diff selection.
func (p *Panel) detailEditor() *texteditor.TextEditor {
	switch {
	case p.Composing:
		return p.MsgEditor
	case p.Editing:
		return p.Editor
	}
	return nil
}

// composeHint is the message editor's status-row help.
func (p *Panel) composeHint() string {
	return "commit message · ctrl+s commit · esc cancel"
}

// handleComposeKey routes keys while the message editor is up.
func (p *Panel) handleComposeKey(msg tea.KeyMsg) {
	switch msg.String() {
	case "esc":
		p.stopCompose()
		p.Refresh()
	case "ctrl+s":
		p.commitCompose()
	default:
		p.MsgEditor.Update(msg)
	}
}

// ---------- type picker ----------

// handleTypeKey drives the conventional-commit type picker.
func (p *Panel) handleTypeKey(msg tea.KeyMsg) {
	types := p.pickerTypes()
	i := indexOf(types, p.composeType)
	switch msg.String() {
	case "esc":
		p.prompt, p.digest = promptNone, nil
	case "enter":
		p.prompt = promptNone
		p.openCompose(p.composeType)
	case "left", "up", "shift+tab":
		p.composeType = types[(i-1+len(types))%len(types)]
	case "right", "down", "tab":
		p.composeType = types[(i+1)%len(types)]
	default:
		// First letter jumps, as the method picker in the URL bar does.
		if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
			r := strings.ToLower(string(msg.Runes))
			for n := 1; n <= len(types); n++ {
				c := types[(i+n)%len(types)]
				if strings.HasPrefix(c, r) {
					p.composeType = c
					break
				}
			}
		}
	}
}

func indexOf(ss []string, s string) int {
	for i, v := range ss {
		if v == s {
			return i
		}
	}
	return 0
}

// typePickerFoot renders the picker into the single footer row, shrinking to
// fit: full names, then three-letter abbreviations, then the selected type
// alone with arrows. The frame-size regression renders down to 50 columns and
// a row wider than the pane would wrap and scroll the whole frame.
func (p *Panel) typePickerFoot(width int) string {
	types := p.pickerTypes()
	sel := indexOf(types, p.composeType)

	build := func(label func(string) string) string {
		var b strings.Builder
		b.WriteString(" type ")
		for i, t := range types {
			if i > 0 {
				b.WriteString(" ")
			}
			if i == sel {
				b.WriteString(theme.PromptStyle.Render(" " + label(t) + " "))
			} else {
				b.WriteString(theme.MutedStyle.Render(label(t)))
			}
		}
		return b.String()
	}

	full := build(func(t string) string { return t })
	if ansi.StringWidth(full) <= width {
		return full
	}
	short := build(func(t string) string { return typeAbbrev[t] })
	if ansi.StringWidth(short) <= width {
		return short
	}
	// Last rung: the selection and the arrows telling you it can move. The
	// truncate is a backstop for a pane too narrow even for that.
	minimal := theme.MutedStyle.Render(" ‹ ") +
		theme.PromptStyle.Render(" "+p.composeType+" ") +
		theme.MutedStyle.Render(" ›")
	return ansi.Truncate(minimal, width, "…")
}

// pickerTypes is the repository's type-enum, or the conventional eleven.
func (p *Panel) pickerTypes() []string {
	if len(p.composeRules.Types) > 0 {
		return p.composeRules.Types
	}
	return commitmsg.DefaultRules().Types
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
