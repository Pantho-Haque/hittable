package screens

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/hittable/shellapp/internal/document"
	"github.com/hittable/shellapp/internal/llmhost"
	"github.com/hittable/shellapp/ui/components/requesteditor"
	"github.com/hittable/shellapp/ui/theme"
)

func (m *MainScreen) View() string {
	// Components that mark their own zones render their own hover state.
	m.Git.Hover, m.Palette.Hover, m.URLBar.Hover, m.Response.Hover = m.HoverZone, m.HoverZone, m.HoverZone, m.HoverZone
	m.Git.Spinner = m.Spinner.View()
	m.Palette.Spinner = m.Spinner.View()

	explorerView := m.Explorer.View()

	var mainView string
	if m.Palette.Open {
		mainView = m.Zones.Mark("palette", m.Palette.View(m.Zones))
	} else if m.ExtOpen {
		mainView = m.Zones.Mark("ext_panel", m.ExtPanel.View())
	} else if m.GitOpen {
		mainView = m.Zones.Mark("git_panel", m.Git.View(m.Zones))
	} else if m.ShowHelp {
		mainView = m.renderHelp()
	} else if m.ActiveFile == "" {
		mainView = m.renderEmptyMain()
	} else {
		doc := m.Store.Get(m.ActiveFile)
		if doc == nil {
			mainView = m.renderEmptyMain()
		} else if doc.Kind == document.KindBinary {
			mainView = m.renderBinaryPlaceholder()
		} else if doc.Kind == document.KindHit && m.ViewMode == ViewRunner {
			mainView = m.renderRunnerView()
		} else {
			mainView = m.renderTextView()
		}
	}

	sepStyle := lipgloss.NewStyle().
		Foreground(theme.BorderColor).
		Background(theme.BgColor)
	if m.dragKind == "explorer" || m.sepHover == "explorer" {
		sepStyle = sepStyle.Foreground(theme.PrimaryColor).Bold(true)
	}
	separator := sepStyle.Render("│")

	mainCol := lipgloss.JoinVertical(lipgloss.Left, mainView, m.renderTermStrip())
	if m.Term.Open {
		mainCol = lipgloss.JoinVertical(lipgloss.Left, mainCol, m.Zones.Mark("term_view", m.Term.View()))
	}
	split := lipgloss.JoinHorizontal(lipgloss.Top, explorerView, separator, mainCol)
	if m.explorerHidden() {
		split = mainCol
	}
	footer := m.renderFooter()

	return lipgloss.JoinVertical(lipgloss.Left, m.renderTopBar(), split, footer)
}

func (m *MainScreen) renderEmptyMain() string {
	inner, h := m.MainWidth-2, m.MainH-2
	hints := theme.MutedStyle.Render("↑↓ move · ⏎ open · ctrl+n new file · ctrl+p find · ctrl+j terminal · ? help")
	short := theme.MutedStyle.Render("↑↓ move · ⏎ open · ? help")
	cmd := func(c, d string) string {
		return theme.HelpKeyStyle.Width(20).Render(c) + theme.HelpDescStyle.Render(d)
	}
	// The model row reflects what is actually on disk: telling someone to
	// enable something they already enabled is noise. Installed() is two
	// os.Stat calls, so it is cheap enough for a render path.
	modelRow := cmd("hittable model enable", "local model for AI commit messages")
	if llmhost.Installed() {
		modelRow = cmd("hittable model status", "local model: installed")
	}
	commands := lipgloss.JoinVertical(lipgloss.Left,
		theme.HelpTitle.Render("Get started from the shell"),
		cmd("hittable init", "create the hittable/ template here"),
		cmd("hittable -i <file>", "import a Postman or Insomnia collection"),
		cmd("hittable -e postman", "export hittable/ as a Postman collection"),
		cmd("hittable -e insomnia", "export hittable/ as an Insomnia collection"),
		cmd("hittable run <path>", "send .hit files without the UI (--json)"),
		cmd("hittable mcp", "let Claude and other AI tools use your requests"),
		modelRow,
		cmd("hittable uninstall", "remove hittable from this machine"),
		cmd("hittable -h", "all options"),
	)
	if _, err := os.Stat(m.HittableDir); err != nil {
		commands = lipgloss.JoinVertical(lipgloss.Left, commands, "",
			theme.MutedStyle.Render("No hittable/ folder here yet — run hittable init, import a collection, or create a .hit file."))
	}

	// Progressively poorer layouts; the first that fits the pane wins. A pane
	// this one overflows would scroll the whole frame, so "fits" is checked in
	// both directions rather than assumed.
	joinc := func(parts ...string) string { return lipgloss.JoinVertical(lipgloss.Center, parts...) }
	for _, content := range []string{
		joinc(theme.Logo(), "", hints, "", commands),
		joinc(theme.Wordmark(), "", hints, "", commands),
		joinc(theme.Wordmark(), "", hints),
		joinc(theme.Wordmark(), "", short),
		theme.Wordmark(),
		short,
		"",
	} {
		if lipgloss.Height(content) <= h && lipgloss.Width(content) <= inner {
			body := lipgloss.Place(inner, h, lipgloss.Center, lipgloss.Center, content)
			return theme.UnfocusedBorderStyle.Width(inner).Height(h).Render(body)
		}
	}
	return theme.UnfocusedBorderStyle.Width(inner).Height(h).Render("")
}

func (m *MainScreen) renderRunnerView() string {
	var sections []string

	breadcrumb := theme.BreadcrumbStyle.Render(m.relPath())
	sections = append(sections, breadcrumb)
	sections = append(sections, m.Zones.Mark("urlbar", m.URLBar.View(m.Zones)))

	tabs := m.renderTabs()
	sections = append(sections, tabs)

	switch m.ActiveTab {
	case requesteditor.TabParams:
		sections = append(sections, m.Zones.Mark("editor", m.Params.View()))
	case requesteditor.TabHeaders:
		sections = append(sections, m.Zones.Mark("editor", m.Headers.View()))
	case requesteditor.TabCapture:
		sections = append(sections, m.Zones.Mark("editor", m.Capture.View()))
	case requesteditor.TabBody:
		// The type line above and the file list below share the editor box's
		// rows, keeping at least two (one text row and the status row).
		inner, w := m.EditorHeight-2, m.MainWidth-4
		var top []string
		if inner > 2 {
			top = []string{m.renderBodyType(w)}
		}
		files := m.bodyFileLines(w, min(3, inner-2-len(top)))
		m.Body.SetSize(w, inner-len(top)-len(files))
		sections = append(sections, top...)
		sections = append(sections, m.Zones.Mark("editor", m.Body.View()))
		sections = append(sections, files...)
	}

	sections = append(sections, m.Zones.Mark("response", m.Response.View(m.Zones, m.Focus == FocusResponse)))

	content := lipgloss.JoinVertical(lipgloss.Left, sections...)

	return theme.UnfocusedBorderStyle.
		Width(m.MainWidth - 2).
		Height(m.MainH - 2).
		MaxHeight(m.MainH).
		Render(content)
}

func (m *MainScreen) renderTextView() string {
	header := m.renderEditorHeader()
	if !m.isMarkdown() {
		return lipgloss.JoinVertical(lipgloss.Left, header, m.Zones.Mark("editor", m.TextEd.View()))
	}

	var body string
	switch m.MdMode {
	case MdPreview:
		m.Preview.SetContent(m.TextEd.GetContent())
		body = m.Zones.Mark("md_pane", m.Preview.View(m.Focus == FocusPreview))
	case MdSplit:
		m.Preview.SetContent(m.TextEd.GetContent())
		body = lipgloss.JoinHorizontal(lipgloss.Top,
			m.Zones.Mark("editor", m.TextEd.View()),
			m.Zones.Mark("md_pane", m.Preview.View(m.Focus == FocusPreview)))
	default:
		body = m.Zones.Mark("editor", m.TextEd.View())
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, body)
}

// renderEditorHeader is the breadcrumb plus the right-aligned toggles: fold
// all / expand all for any file with a collapsible block, and the
// Text | Preview | Split switch for Markdown.
//
// Every width decision is made on the plain labels, because the rendered
// toggles carry zone markers that lipgloss.Width counts but the terminal never
// draws. The toggles shrink and then drop rather than overflow: a wrapped
// header scrolls the whole frame, which puts every mouse coordinate out of
// step with the layout.
func (m *MainScreen) renderEditorHeader() string {
	showFold := m.TextEd.Foldable()
	showMd := m.isMarkdown()

	arrow, word := "▾", "Collapse"
	if m.TextEd.AnyFolded() {
		arrow, word = "▸", "Expand"
	}
	foldFull, foldShort := "[ "+arrow+" "+word+" ]", "[ "+arrow+" ]"
	mdFull, mdShort := "[ Text | Preview | Split ]", "[ T | P | S ]"
	foldTxt, mdTxt := foldFull, mdFull

	const minCrumb = 8
	width := func() int {
		w := 0
		if showFold {
			w += lipgloss.Width(foldTxt)
		}
		if showMd {
			if w > 0 {
				w++ // the space between the two toggles
			}
			w += lipgloss.Width(mdTxt)
		}
		return w
	}
	// Shrink the wordier toggle first, then the fold one, then drop them —
	// the Markdown switch survives longest because it is the only way back
	// out of Preview with the mouse.
	if width()+minCrumb > m.MainWidth {
		mdTxt = mdShort
	}
	if width()+minCrumb > m.MainWidth {
		foldTxt = foldShort
	}
	if width()+minCrumb > m.MainWidth {
		showFold = false
	}
	if width() > m.MainWidth {
		showMd = false
	}

	seg := func(id, label string, mode MdMode) string {
		st := theme.MutedStyle
		if m.MdMode == mode {
			st = theme.TabActiveStyle
		} else if m.HoverZone == id {
			st = theme.HoverStyle
		}
		return m.Zones.Mark(id, st.Render(label))
	}

	var parts []string
	if showFold {
		parts = append(parts, m.Zones.Mark("fold_all",
			theme.Hoverable(m.HoverZone == "fold_all", theme.MutedStyle).Render(foldTxt)))
	}
	if showMd {
		text, preview, split := "Text", "Preview", "Split"
		if mdTxt == mdShort {
			text, preview, split = "T", "P", "S"
		}
		parts = append(parts, "[ "+seg("md_text", text, MdText)+" | "+
			seg("md_preview", preview, MdPreview)+" | "+seg("md_split", split, MdSplit)+" ]")
	}

	rightW := width()
	room := m.MainWidth - rightW - 1
	if len(parts) == 0 || room < 1 {
		return theme.BreadcrumbStyle.Render(ansi.Truncate(m.relPath(), m.MainWidth, "…"))
	}
	crumb := theme.BreadcrumbStyle.Render(ansi.Truncate(m.relPath(), room, "…"))
	gap := max(m.MainWidth-lipgloss.Width(crumb)-rightW, 1)
	return crumb + strings.Repeat(" ", gap) + strings.Join(parts, " ")
}

// setMdMode switches the Markdown view and re-lays out the panes.
func (m *MainScreen) setMdMode(mode MdMode) {
	m.MdMode = mode
	m.SetSize(m.Width, m.Height)
	switch mode {
	case MdPreview:
		m.blurAll()
		m.Focus = FocusPreview
		m.Preview.ScrollY = 0
	default:
		m.Focus = FocusTextEditor
		m.focusCurrent()
	}
}

// renderBinaryPlaceholder shows a friendly "Binary file" message instead of
// dumping non-text bytes into the text editor. Used when openFileRaw
// detected null bytes in the first 8KB or a file larger than the editor cap.
func (m *MainScreen) renderBinaryPlaceholder() string {
	breadcrumb := theme.BreadcrumbStyle.Render(m.relPath())
	doc := m.Store.Get(m.ActiveFile)
	label := ""
	if doc != nil {
		label = fileLabel(m.ActiveFile, doc.RawContent)
	}
	note := "Not shown as text, and never changed from here."
	if isImage(m.ActiveFile) {
		note = "A terminal can't draw it; the web app shows it as a picture. Never changed from here."
	}
	msg := lipgloss.NewStyle().
		Foreground(theme.MutedColor).
		Padding(2, 2).
		Render(label + "\n\n" + note)
	return lipgloss.JoinVertical(lipgloss.Left, breadcrumb, msg)
}

func (m *MainScreen) renderTabs() string {
	tabs := []struct {
		name string
		key  string
		tab  requesteditor.Tab
	}{
		{"Params", "1", requesteditor.TabParams},
		{"Headers", "2", requesteditor.TabHeaders},
		{"Body", "3", requesteditor.TabBody},
		{"Capture", "4", requesteditor.TabCapture},
	}

	var parts []string
	if m.Focus == FocusTabBar {
		parts = append(parts, theme.TabBarFocusedStyle.Render("▸"))
	} else {
		parts = append(parts, " ")
	}
	for _, t := range tabs {
		style := theme.TabInactiveStyle
		if m.ActiveTab == t.tab {
			style = theme.TabActiveStyle
		} else if m.HoverZone == "tab_"+t.name {
			style = theme.HoverStyle
		}
		label := t.name
		if t.tab == requesteditor.TabParams && m.Params.InvalidJSON || t.tab == requesteditor.TabHeaders && m.Headers.InvalidJSON || t.tab == requesteditor.TabCapture && m.Capture.InvalidJSON {
			label += " ⚠"
		}
		parts = append(parts, m.Zones.Mark("tab_"+t.name, style.Render(fmt.Sprintf("[%s]", label))))
	}

	runnerStyle := theme.MutedStyle
	textStyle := theme.MutedStyle
	if m.ViewMode == ViewRunner {
		runnerStyle = theme.TabActiveStyle
	} else {
		textStyle = theme.TabActiveStyle
	}
	if m.HoverZone == "toggle_runner" {
		runnerStyle = theme.HoverStyle
	}
	if m.HoverZone == "toggle_text" {
		textStyle = theme.HoverStyle
	}

	runnerText := m.Zones.Mark("toggle_runner", runnerStyle.Render("Runner"))
	textText := m.Zones.Mark("toggle_text", textStyle.Render("Text"))
	toggleStr := "[ " + runnerText + " | " + textText + " ]"

	partsStr := strings.Join(parts, " ")
	gap := m.MainWidth - 2 - lipgloss.Width(partsStr) - lipgloss.Width(toggleStr)
	if gap < 0 {
		gap = 0
	}

	return lipgloss.JoinHorizontal(lipgloss.Top,
		partsStr,
		strings.Repeat(" ", gap),
		toggleStr,
	)
}

type helpRow struct{ key, desc string }

var helpSections = []struct {
	title string
	rows  []helpRow
}{
	{"Global", []helpRow{
		{"ctrl+b", "toggle explorer / main pane"},
		{"ctrl+r  ctrl+⏎", "send request"},
		{"ctrl+s", "save now (autosave is on)"},
		{"ctrl+t", "runner ⇄ text view (.hit)"},
		{"ctrl+y", "copy as curl / response body"},
		{"ctrl+p  alt+f", "find file · live grep"},
		{"ctrl+j  ctrl+`", "toggle integrated terminal"},
		{"ctrl+g  alt+g  F5", "toggle Git panel"},
		{"alt+b", "hide / show the sidebar"},
		{"drag borders", "resize sidebar · terminal · editor/response · md split"},
		{"drag any text", "select a block of the screen · ctrl+c copies"},
		{"esc", "close file / dismiss"},
		{"?  F1", "this help"},
		{"ctrl+c", "quit (copies a selection first)"},
	}},
	{"Editor", []helpRow{
		{"ctrl+z  ctrl+y", "undo · redo"},
		{"ctrl+c  ctrl+x  ctrl+v", "copy · cut · paste"},
		{"ctrl+a", "select all"},
		{"drag  shift+←→↑↓", "select · double-click a word"},
		{"ctrl+f  ⏎  ↑↓", "find · next / prev match"},
		{"⇥  ⏎  ctrl+a", "(in find) replace · one · all"},
		{"ctrl+g", "go to line"},
		{"ctrl+o  click ▾▸", "fold · unfold the block at the cursor"},
		{"alt+o  ⌥o  click [ ▾ ]", "collapse · expand every block"},
		{"ctrl+space", "suggestions (also after 2 typed chars)"},
		{"↑↓  ⇥ ⏎  esc", "in suggestions: select · accept · close"},
		{"ctrl+l", "format JSON body"},
		{"alt+z  ⌥z", "word wrap on / off"},
		{"shift+wheel", "scroll sideways (wrap off)"},
		{"ctrl+←/→  alt+←/→", "jump by word"},
		{"tab  shift+tab", "indent 2 spaces · leave"},
	}},
	{"Extensions (alt+x)", []helpRow{
		{"alt+x  ⌥x", "Extensions panel: search, install, manage, read"},
		{"in the panel", "type to search · ↑↓ · ⏎ install · tab page · 1/2/3 tabs"},
		{"i u e U", "(on the page) install · uninstall · enable/disable · update"},
		{"alt+p  ⌥p", "command palette: extension commands, themes, settings"},
		{"alt+h", "hover information at the cursor"},
		{"F12  shift+F12", "go to definition · references"},
		{"F2", "rename symbol"},
		{"alt+.", "quick fixes and refactorings"},
		{"alt+shift+f", "format document"},
		{"F8", "next problem in the file"},
		{"⇥ in a list", "check rows of a multi-select picker"},
	}},
	{"Explorer", []helpRow{
		{"↑↓  j k", "move"},
		{"⏎  l  h", "open · expand · collapse"},
		{"home end  G", "top / bottom"},
		{"pgup pgdn", "page up / down"},
		{"x  right-click", "context menu"},
		{"ctrl+n  ctrl+f", "new file / new folder"},
		{"ctrl+e  ctrl+d", "rename / delete"},
		{"r", "refresh tree"},
		{"/  g", "find file by name · git panel"},
	}},
	{"Terminal (ctrl+j)", []helpRow{
		{"ctrl+b", "back to the explorer"},
		{"ctrl+c", "copy selection, else interrupt"},
		{"drag  ctrl+c", "select output text · copy it"},
		{"wheel  shift+↑↓", "scroll back (5000 lines)"},
		{"ctrl+v", "paste"},
		{"any key", "restart the shell after exit"},
	}},
	{"Git (ctrl+g)", []helpRow{
		{"1-5  h l", "switch section"},
		{"tab", "file list ⇄ diff"},
		{"s u  a A", "stage · unstage · all · all"},
		{"s u d in diff", "stage · unstage/revert · revert hunk or selected lines"},
		{"shift+↑↓", "select diff lines"},
		{"d  D", "discard file · undo all changes"},
		{"c  S", "commit (type picker, then compose) · stash"},
		{"←/→ ⏎", "pick commit type · open the message editor"},
		{"ctrl+s", "commit the message · esc cancels (draft kept)"},
		{"ctrl+r", "redraft with the model, when one is installed"},
		{"p P f  y", "push · pull · fetch · sync"},
		{"e", "edit working copy in preview"},
		{"v  z  w", "inline⇄split · wrap · ignore ws"},
		{"F  ⏎ on ⋯", "whole file ⇄ changes · show folded lines"},
		{"drag │ ─", "resize list · graph · diff columns"},
		{"drag  ctrl+c", "select diff lines · copy"},
		{"n d", "new / delete branch"},
		{"b", "inline blame in the editor"},
		{"!", "full output of the last git command (opens itself when one fails)"},
		{"/", "search commits / filter files"},
	}},
	{"Runner", []helpRow{
		{"tab  shift+tab", "url → tabs → editor → response"},
		{"⏎ on url", "method picker"},
		{"ctrl+←/→", "cycle method"},
		{"alt+1/2/3/4", "params / headers / body / capture"},
		{"ctrl+l", "format body JSON"},
		{"alt+t  ⌥t  click", "body type: json · text · form · multipart · file"},
		{"alt+a  ⌥a", "attach a file (palette · alt+a again: type a path)"},
		{"ctrl+f", "search response"},
		{"h", "response headers"},
	}},
	{"Markdown", []helpRow{
		{"ctrl+t", "Text → Preview → Split"},
		{"tab", "editor ⇄ preview in split view"},
		{"jk ↑↓ g G", "scroll the preview"},
	}},
	{"Find (ctrl+p)", []helpRow{
		{"ctrl+p  /", "find file by name (fuzzy)"},
		{"alt+f", "live grep file contents"},
		{"tab", "switch between the two"},
		{"↑↓  ⏎", "move · open at that line"},
	}},
}

// helpBody lays the reference out in as many columns as the pane fits,
// filling the shortest column each time so they come out even. Every entry is
// built to exactly one line — a styled fixed-width key column would wrap the
// longer chords and slide the two halves out of step.
func (m *MainScreen) helpBody(inner int) []string {
	keyW := 0
	for _, sec := range helpSections {
		for _, r := range sec.rows {
			keyW = max(keyW, lipgloss.Width(r.key))
		}
	}
	keyW += 2

	pad := func(s string, w int) string {
		return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
	}
	var blocks [][]string
	colWidth := 0
	for _, sec := range helpSections {
		lines := []string{"", theme.HelpTitle.Render(sec.title)}
		for _, r := range sec.rows {
			lines = append(lines, theme.HelpKeyStyle.Render(pad(r.key, keyW))+theme.HelpDescStyle.Render(r.desc))
		}
		for _, l := range lines {
			colWidth = max(colWidth, lipgloss.Width(l))
		}
		blocks = append(blocks, lines)
	}

	const gap = 3
	n := min(max((inner+gap)/(colWidth+gap), 1), len(blocks))
	cols := make([][]string, n)
	for _, b := range blocks {
		i := 0
		for j := range cols {
			if len(cols[j]) < len(cols[i]) {
				i = j
			}
		}
		cols[i] = append(cols[i], b...)
	}

	rows := 0
	for _, c := range cols {
		rows = max(rows, len(c))
	}
	out := make([]string, rows)
	for y := range out {
		var line string
		for _, c := range cols {
			cell := ""
			if y < len(c) {
				cell = c[y]
			}
			line += pad(cell, colWidth+gap)
		}
		out[y] = strings.TrimRight(line, " ")
	}
	return out
}

func (m *MainScreen) renderHelp() string {
	inner, h := m.MainWidth-2, m.MainH-2
	head := theme.Wordmark() + theme.MutedStyle.Render("   keyboard reference")
	body := m.helpBody(inner - 2) // the padding below eats two columns

	// Taller than the pane: scroll it rather than silently cutting shortcuts.
	avail := max(h-lipgloss.Height(head)-2, 1)
	foot := "press ? or esc to close"
	if len(body) > avail {
		m.HelpScroll = min(max(m.HelpScroll, 0), len(body)-avail)
		body = body[m.HelpScroll : m.HelpScroll+avail]
		foot = "↑↓ / wheel scroll · ? or esc to close"
	} else {
		m.HelpScroll = 0
	}

	out := lipgloss.JoinVertical(lipgloss.Left,
		head, strings.Join(body, "\n"), "", theme.MutedStyle.Render(foot))
	out = lipgloss.NewStyle().Padding(0, 1).MaxHeight(h).MaxWidth(inner).Render(out)
	return theme.UnfocusedBorderStyle.Width(inner).Height(h).Render(out)
}

// renderTermStrip is the one-row, clickable "TERMINAL" bar between the main
// pane and the terminal panel.
func (m *MainScreen) renderTermStrip() string {
	arrow := "▸"
	if m.Term.Open {
		arrow = "▾"
	}
	label := arrow + " TERMINAL"
	st := theme.TermStripStyle
	if m.TermFocused {
		st = theme.TermStripFocusedStyle
	}
	hint := "  ctrl+j toggle"
	if m.TermFocused {
		hint = "  ctrl+j hide · ctrl+b explorer · drag selects, ctrl+c copies · drag this bar to resize"
	}
	if off := m.Term.ScrollOffset; off > 0 {
		hint = fmt.Sprintf("  ↑ scrollback %d/%d · any key returns", off, m.Term.ScrollbackLen())
	}
	line := theme.Hoverable(m.HoverZone == "term_strip" || m.dragKind == "term", st).Render(label) +
		theme.MutedStyle.Background(theme.SurfaceColor).Render(hint)
	line = ansi.Truncate(line, m.MainWidth, "")
	if w := lipgloss.Width(line); w < m.MainWidth {
		line += lipgloss.NewStyle().Background(theme.SurfaceColor).Render(strings.Repeat(" ", m.MainWidth-w))
	}
	return m.Zones.Mark("term_strip", line)
}
