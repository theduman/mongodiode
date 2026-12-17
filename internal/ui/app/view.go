package app

import (
	"fmt"
	"github.com/theduman/mongodiode/internal/tuikit/spin"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/theduman/mongodiode/internal/tuikit/grid"
	"github.com/theduman/mongodiode/internal/tuikit/keys"
	"github.com/theduman/mongodiode/internal/tuikit/picker"
	"github.com/theduman/mongodiode/internal/tuikit/style"
	"github.com/theduman/mongodiode/internal/tuikit/termtext"
)

type lipglossStyle = lipgloss.Style

func lipglossFg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool { return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h }

const (
	tabsY      = 1
	bodyTop    = 2
	headerRows = 3 // query bar (2 lines), view switcher line
)

func (m *Model) bodyHeight() int { return max(m.height-4, 4) }
func (m *Model) statusY() int    { return m.height - 2 }

func (m *Model) sideRect() rect {
	if !m.sideVisible {
		return rect{}
	}
	return rect{0, bodyTop, m.sideW, m.bodyHeight()}
}

func (m *Model) mainRect() rect {
	x := 0
	if m.sideVisible {
		x = m.sideW
	}
	return rect{x, bodyTop, max(m.width-x, 10), m.bodyHeight()}
}

func (m *Model) contentRect() rect {
	r := m.mainRect()
	return rect{r.x, r.y + headerRows, r.w, max(r.h-headerRows, 1)}
}

func (m *Model) contentHeight() int { return m.contentRect().h }

func padTo(s string, w int) string {
	sw := ansi.StringWidth(s)
	if sw > w {
		return ansi.Truncate(s, w, "")
	}
	return s + strings.Repeat(" ", w-sw)
}

func (m *Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "mongodiode"
	return v
}

func (m *Model) render() string {
	if m.width < 20 || m.height < 10 {
		return "window too small"
	}
	// Database text is made visible where it enters the UI (termtext.Line /
	// Block); Frame drops any escape sequence that still slipped through.
	return termtext.Frame(m.compose())
}

func (m *Model) compose() string {
	lines := []string{m.renderTitle()}
	border := style.Dim.Render("│")
	if m.focusSide {
		border = style.AccentS.Render("│")
	}
	mw := m.mainRect().w
	tabs := m.renderTabs()
	if m.sideVisible {
		tabs = strings.Repeat(" ", m.sideW-1) + border + tabs
	}
	lines = append(lines, tabs)
	bh := m.bodyHeight()
	main := m.renderMain()
	var side []string
	if m.sideVisible {
		side = m.renderSidebar(m.sideW-1, bh)
	}
	for i := 0; i < bh; i++ {
		l := ""
		if m.sideVisible {
			l = padTo(side[i], m.sideW-1) + border
		}
		ml := ""
		if i < len(main) {
			ml = main[i]
		}
		lines = append(lines, l+padTo(ml, mw))
	}
	lines = append(lines, m.renderStatus(), m.renderCmdLine())
	base := strings.Join(lines, "\n")

	var layers []*lipgloss.Layer
	if m.whichKey && len(m.keyState.Pending) > 0 {
		if s, r := m.renderWhichKey(); s != "" {
			layers = append(layers, lipgloss.NewLayer(s).X(r.x).Y(r.y).Z(1))
		}
	}
	if m.popup != nil {
		s, r := m.renderPopup()
		layers = append(layers, lipgloss.NewLayer(s).X(r.x).Y(r.y).Z(2))
	}
	if m.mode == modeBar && m.comp.open {
		s, r := m.renderComp()
		layers = append(layers, lipgloss.NewLayer(s).X(r.x).Y(r.y).Z(3))
	}
	if len(layers) == 0 {
		return base
	}
	return lipgloss.NewCompositor(append([]*lipgloss.Layer{lipgloss.NewLayer(base)}, layers...)...).Render()
}

func (m *Model) renderTitle() string {
	left := style.Title.Render(" 🍃 " + m.sideTitle())
	if b := m.curBuf(); b != nil {
		left += style.Dim.Render(" ▸ ") + style.Base.Render(termtext.Line(b.FullName()))
	}
	var badges []string
	if src := m.sources[m.active]; src != nil {
		info := src.ServerInfo()
		c := src.Conn()
		badges = append(badges, style.Muted.Render(termtext.Line(info.Topology)))
		switch {
		case info.TLS && !c.Insecure():
			badges = append(badges, style.OK.Render("TLS ✓"))
		case info.TLS && !c.IsLoopback():
			// encrypted, but tlsInsecure skips the certificate check:
			// anyone in between could have answered
			badges = append(badges, style.Warn.Render(" TLS (unverified) "))
		case info.TLS:
			badges = append(badges, style.OK.Render("TLS"))
		case !c.IsLoopback():
			badges = append(badges, style.Danger.Render(" ⚠ no TLS "))
		}
		switch {
		case info.NoAuth:
			badges = append(badges, style.Warn.Render(" ⚠ RW (no auth) "))
		case info.RWUser():
			badges = append(badges, style.Warn.Render(" ⚠ RW user "))
		}
		badges = append(badges, style.Dim.Render("MongoDB "+termtext.Line(info.Version)))
	}
	right := strings.Join(badges, " ") + " "
	gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		return padTo(left, m.width)
	}
	return left + strings.Repeat(" ", gap) + right
}

type tabItem struct{ x0, x1, idx int }

func (m *Model) tabLabel(i int) string {
	b := m.buffers[i]
	if b.Loading {
		return fmt.Sprintf(" %d %s %s ", i+1, b.Title(), spin.Frame(m.opts.Now()))
	}
	return fmt.Sprintf(" %d %s ", i+1, b.Title())
}

const tabPlus = " + "

// noTabs is the tab line when nothing is open.
func (m *Model) noTabs() string {
	if k := m.keymap.Hint("find"); k != "" {
		return "  no buffers — " + k + " opens a collection  "
	}
	return "  no buffers  "
}

// tabSpot is where the current tab was when it was last scrolled into view.
type tabSpot struct {
	buf           *Buffer
	x0, x1, avail int
}

// tabLayout returns the visible part of each tab. The tabs are one strip over
// the main area, scrolled by tabLeft; [+] follows the last tab and stays at the
// right edge when the strip is longer than the screen.
func (m *Model) tabLayout() []tabItem {
	r := m.mainRect()
	avail := r.w - ansi.StringWidth(tabPlus) - 1
	strip := make([]tabItem, len(m.buffers))
	end := 0
	for i := range m.buffers {
		w := ansi.StringWidth(m.tabLabel(i))
		strip[i] = tabItem{end, end + w, i}
		end += w + 1
	}
	if b := m.curBuf(); b != nil {
		// Only when the current tab changed or moved, so that the wheel can
		// scroll away from it.
		c := strip[m.cur]
		if spot := (tabSpot{b, c.x0, c.x1, avail}); spot != m.tabSpot {
			m.tabSpot = spot
			m.tabLeft = min(max(m.tabLeft, c.x1-avail), c.x0)
		}
	} else {
		end = ansi.StringWidth(m.noTabs())
	}
	m.tabLeft = max(min(m.tabLeft, end-1-avail), 0)

	var items []tabItem
	for _, it := range strip {
		x0, x1 := max(it.x0-m.tabLeft, 0), min(it.x1-m.tabLeft, avail)
		if x0 < x1 {
			items = append(items, tabItem{r.x + x0, r.x + x1, it.idx})
		}
	}
	x := r.x + min(end-m.tabLeft, avail+1)
	return append(items, tabItem{x, x + ansi.StringWidth(tabPlus), -1})
}

// renderTabs draws the tab line of the main area (without the sidebar's part).
func (m *Model) renderTabs() string {
	items := m.tabLayout()
	r := m.mainRect()
	var b strings.Builder
	for i := range m.buffers {
		st := style.TabOff
		if i == m.cur {
			st = style.TabOn
		}
		b.WriteString(st.Render(m.tabLabel(i)) + " ")
	}
	if len(m.buffers) == 0 {
		b.WriteString(style.Dim.Render(m.noTabs()))
	}
	w := items[len(items)-1].x0 - r.x // up to [+]
	// The column before [+] stays empty.
	tabs := padTo(ansi.Cut(b.String(), m.tabLeft, m.tabLeft+w-1), w)
	return padTo(tabs+style.Button.Render(tabPlus), r.w)
}

// ---------------------------------------------------------------- header lines

type switcherItem struct {
	x0, x1 int
	what   string // "table", "tree", "json", "indexes", "prev", "next"
}

func (m *Model) switcherLayout(b *Buffer, w int) ([]switcherItem, string) {
	var items []switcherItem
	var sb strings.Builder
	x := 1
	sb.WriteString(" ")
	for i, name := range []string{"JSON", "Table", "Tree", "Indexes"} {
		label := " " + name + " "
		if viewMode(i) == b.View {
			sb.WriteString(style.TabOn.Render(label))
		} else {
			sb.WriteString(style.Muted.Render(label))
		}
		items = append(items, switcherItem{x, x + len(label), strings.ToLower(name)})
		x += len(label) + 1
		sb.WriteString(" ")
	}
	left := sb.String()
	if b.View == viewIndexes { // no pages
		return items, padTo(left, w)
	}
	rng := b.rangeText()
	if b.View == viewJSON {
		rng = "" // the JSON view shows it on its own first line
	}
	prevS, nextS := style.Button, style.Button
	if b.AtStart {
		prevS = style.Dim
	}
	if b.AtEnd {
		nextS = style.Dim
	}
	sep := ""
	if rng != "" {
		sep = "   "
	}
	right := style.Base.Render(rng) + sep + prevS.Render("◀") + " " + nextS.Render("▶") + " "
	rw := ansi.StringWidth(right)
	gap := max(w-ansi.StringWidth(left)-rw, 1)
	px := ansi.StringWidth(left) + gap + ansi.StringWidth(rng) + len(sep)
	items = append(items, switcherItem{px, px + 1, "prev"}, switcherItem{px + 2, px + 3, "next"})
	return items, left + strings.Repeat(" ", gap) + right
}

func (m *Model) gridParams(b *Buffer) grid.Params {
	r := m.contentRect()
	p := grid.Params{
		Cols: b.Cols, Rows: b.Rows, CurRow: b.CurRow, CurCol: b.CurCol, Top: b.Top, Left: b.Left,
		RowNumStart: int(b.Offset) + 1, Width: r.w, Height: r.h,
		Focused: !m.focusSide && m.popup == nil, Hit: m.searchHit(b),
		EmptyMessage: "(no documents)",
	}
	if !b.OffsetKnown {
		p.RowNumStart = 1
	}
	grid.Fit(&p)
	b.Top, b.Left, b.CurRow, b.CurCol = p.Top, p.Left, p.CurRow, p.CurCol
	return p
}

func (m *Model) renderMain() []string {
	r := m.mainRect()
	b := m.curBuf()
	if b == nil {
		return m.renderWelcome()
	}
	_, sw := m.switcherLayout(b, r.w)
	lines := append(m.renderBar(b, r.w), sw)
	ch := m.contentHeight()
	if b.View == viewIndexes { // does not depend on the documents
		return append(lines, m.renderIndexes(b, ch)...)
	}
	switch {
	case b.Err != nil && len(b.Docs) == 0:
		return append(lines, "", style.ErrorText.Render(" "+b.Err.Error()))
	case b.Loading && len(b.Docs) == 0:
		now := m.opts.Now()
		return append(lines, "", style.Dim.Render(" "+spin.Frame(now)+" loading… "+spin.Elapsed(now.Sub(b.busySince))+" (esc: cancel)"))
	}
	switch b.View {
	case viewTree:
		lines = append(lines, m.renderTree(b, r.w, ch)...)
	case viewJSON:
		lines = append(lines, m.renderJSON(b, r.w, ch)...)
	default:
		lines = append(lines, strings.Split(grid.Render(m.gridParams(b)), "\n")...)
	}
	return lines
}

func (m *Model) renderWelcome() []string {
	lines := []string{"", style.Title.Render("  mongodiode") + style.Dim.Render("  — read-only MongoDB browser"), ""}
	for _, t := range m.tips("find collection") {
		lines = append(lines, "    "+style.AccentS.Render(fmt.Sprintf("%-4s", t[0]))+"  "+style.Base.Render(t[1]))
	}
	return lines
}

func (m *Model) renderStatus() string {
	modeName, ms := " NORMAL ", style.Mode
	switch {
	case m.mode == modeCommand:
		modeName, ms = " COMMAND ", style.Mode.Background(style.Purple)
	case m.mode == modeSearch:
		modeName, ms = " SEARCH ", style.Mode.Background(style.Yellow)
	case m.mode == modeBar:
		modeName, ms = " "+strings.ToUpper(fieldLabels[m.field])+" ", style.Mode.Background(style.Cyan)
	case m.popup != nil:
		modeName, ms = " POPUP ", style.Mode.Background(style.Accent)
	}
	st := style.Status
	sep := st.Foreground(style.FgDim).Render(" │ ")
	parts := []string{ms.Render(modeName)}
	if m.focusSide {
		parts = append(parts, st.Render(" sidebar"))
	}
	if b := m.curBuf(); b != nil {
		parts = append(parts, st.Render(" "+termtext.Line(b.FullName())), sep+st.Render(b.View.String()), sep+st.Render(b.rangeText()))
		switch {
		case b.running():
			now := m.opts.Now()
			parts = append(parts, sep+st.Foreground(style.Yellow).Render(spin.Frame(now)+" "+spin.Elapsed(now.Sub(b.busySince))+" · esc: cancel"))
		case b.Elapsed > 0:
			parts = append(parts, sep+st.Foreground(style.FgMuted).Render(fmt.Sprintf("%d ms", b.Elapsed.Milliseconds())))
		}
		if term := m.searchTerm(); term != "" {
			cur, total := m.searchCount(b)
			parts = append(parts, sep+st.Foreground(style.Yellow).Render("/"+term+" "+searchCountText(cur, total)))
		}
	}
	left := strings.Join(parts, "")
	var right string
	if m.keyState.Active() {
		pend := keys.Pretty(m.keyState.Pending)
		if m.keyState.Count > 0 {
			pend = fmt.Sprint(m.keyState.Count) + pend
		}
		right = st.Foreground(style.Yellow).Bold(true).Render(" " + pend + " ")
	} else {
		right = m.keysHint()
	}
	gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 0 {
		return ansi.Truncate(left, m.width, "")
	}
	return left + st.Render(strings.Repeat(" ", gap)) + right
}

func (m *Model) renderCmdLine() string {
	if m.quitAsked() { // also while typing
		return padTo(style.WarnText.Render(" "+m.msg), m.width)
	}
	switch m.mode {
	case modeCommand, modeSearch:
		return padTo(m.input.View(m.width, true, style.Base), m.width)
	case modeBar:
		if m.msgErr && m.msg != "" {
			return padTo(style.ErrorText.Render(" "+m.msg), m.width)
		}
		return padTo(style.Muted.Render(" ⏎ apply · esc cancel · tab next field · ctrl+space suggestions · ↑↓ select"), m.width)
	}
	if m.msg != "" {
		if m.msgErr {
			return padTo(style.ErrorText.Render(" "+m.msg), m.width)
		}
		return padTo(style.Muted.Render(" "+m.msg), m.width)
	}
	return strings.Repeat(" ", m.width)
}

func (m *Model) renderWhichKey() (string, rect) {
	conts := m.keymap.Continuations(m.keyState.Pending, m.keyContext())
	if len(conts) == 0 {
		return "", rect{}
	}
	var items []string
	maxW := 0
	for _, c := range conts {
		it := style.AccentS.Render(fmt.Sprintf("%-6s", keys.Pretty(c.Keys[len(m.keyState.Pending):]))) + style.Base.Render(c.Desc)
		items = append(items, it)
		maxW = max(maxW, ansi.StringWidth(it))
	}
	colW := maxW + 3
	cols := max((m.width-4)/colW, 1)
	rows := (len(items) + cols - 1) / cols
	var lines []string
	for r := 0; r < rows; r++ {
		var l string
		for c := 0; c < cols; c++ {
			if i := c*rows + r; i < len(items) {
				l += padTo(items[i], colW)
			}
		}
		lines = append(lines, l)
	}
	box := picker.Titled(style.Popup.Width(m.width).Render(strings.Join(lines, "\n")), keys.Pretty(m.keyState.Pending)+" …")
	h := lipgloss.Height(box)
	return box, rect{0, m.statusY() - h, m.width, h}
}
