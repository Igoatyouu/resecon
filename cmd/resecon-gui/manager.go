package main

import (
	"context"
	"math"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/Igoatyouu/resecon/internal/engine"
	"github.com/Igoatyouu/resecon/internal/i18n"
)

// managerWindow は SoftEther VPN Client マネージャ風の接続一覧 (メイン画面)。
type managerWindow struct {
	g       *gui
	w       fyne.Window
	visible bool

	status   []engine.Status
	selected string
	selRow   int    // 表で選択表示になっている行 (-1 は無し)。selected と食い違わないよう同期する
	pending  string // 保存直後で、まだ状態一覧に現れていない選択対象

	table   *widget.Table
	details *detailsView
	title   *widget.Label

	connectBtn, disconnectBtn, editBtn, deleteBtn *widget.Button
	upBtn, downBtn                                *widget.Button

	empty      *widget.Label   // shown over the table when there is no profile
	banner     *fyne.Container // "cannot reach the daemon", shown above the table
	bannerText *widget.Label

	// Drag and drop to reorder: the row being dragged, where it would land, the order before the
	// drag (also updated by daemon events during the drag), and the vertical distance moved.
	dragFrom, dragTo int
	dragOrig         []engine.Status
	dragDY           float32
}

var managerColumns = []struct {
	key   string
	width float32
	value func(s engine.Status) string
}{
	{"", 28, func(engine.Status) string { return "≡" }}, // drag handle
	{"col.name", 120, func(s engine.Status) string { return s.Name }},
	{"col.state", 110, func(s engine.Status) string { return stateText(s.State) }},
	{"col.mode", 60, func(s engine.Status) string { return s.Mode }},
	{"col.server", 150, func(s engine.Status) string { return s.Server }},
	{"col.hub", 75, func(s engine.Status) string { return s.Hub }},
	{"col.address", 120, func(s engine.Status) string { return dash(s.Address) }},
	{"col.received", 80, func(s engine.Status) string { return bytesOrDash(s, s.BytesIn) }},
	{"col.sent", 80, func(s engine.Status) string { return bytesOrDash(s, s.BytesOut) }},
	{"col.uptime", 80, func(s engine.Status) string { return dash(uptime(s)) }},
}

func bytesOrDash(s engine.Status, n uint64) string {
	if s.State != engine.StateConnected {
		return "-"
	}
	return formatBytes(n)
}

func newManagerWindow(g *gui) *managerWindow {
	m := &managerWindow{g: g, selRow: -1, dragFrom: -1}
	m.w = g.app.NewWindow("")
	m.w.SetCloseIntercept(func() { m.visible = false; m.w.Hide() })
	m.build()
	m.w.Resize(fyne.NewSize(900, 560))
	return m
}

// build はウィンドウの中身を現在の言語で作る (言語切り替え時にも呼ぶ)。
func (m *managerWindow) build() {
	m.w.SetTitle(i18n.T("mgr.title"))
	m.table = widget.NewTableWithHeaders(
		func() (int, int) { return len(m.status), len(managerColumns) },
		func() fyne.CanvasObject { return newTableCell(m) },
		func(id widget.TableCellID, o fyne.CanvasObject) {
			c := o.(*tableCell)
			s := m.status[id.Row]
			c.row, c.col = id.Row, id.Col
			c.SetText(managerColumns[id.Col].value(s))
			c.TextStyle.Bold = s.Name == m.selected && id.Col != handleCol
			c.Importance = widget.MediumImportance
			c.Alignment = fyne.TextAlignLeading
			if id.Col == handleCol {
				c.Importance, c.Alignment = widget.LowImportance, fyne.TextAlignCenter
			}
			c.Refresh()
		},
	)
	m.table.ShowHeaderColumn = false
	m.table.CreateHeader = func() fyne.CanvasObject {
		return widget.NewLabelWithStyle("header", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	}
	m.table.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		if id.Col >= 0 {
			text := ""
			if k := managerColumns[id.Col].key; k != "" {
				text = i18n.T(k)
			}
			o.(*widget.Label).SetText(text)
		}
	}
	for i, c := range managerColumns {
		m.table.SetColumnWidth(i, c.width)
	}
	m.table.OnSelected = func(id widget.TableCellID) {
		if id.Row >= 0 && id.Row < len(m.status) {
			m.selRow = id.Row
			m.selected = m.status[id.Row].Name
			m.pending = ""
			m.refresh()
		}
	}
	m.selRow = -1

	m.connectBtn = widget.NewButtonWithIcon(i18n.T("btn.connect"), theme.MediaPlayIcon(), func() { m.g.connect(m.selected) })
	m.disconnectBtn = widget.NewButtonWithIcon(i18n.T("btn.disconnect"), theme.MediaStopIcon(), func() { m.g.disconnect(m.selected) })
	newBtn := widget.NewButtonWithIcon(i18n.T("btn.new"), theme.ContentAddIcon(), func() { m.g.openEditor("") })
	m.editBtn = widget.NewButtonWithIcon(i18n.T("btn.properties"), theme.DocumentCreateIcon(), func() { m.g.openEditor(m.selected) })
	m.deleteBtn = widget.NewButtonWithIcon(i18n.T("btn.delete"), theme.DeleteIcon(), m.remove)
	m.upBtn = widget.NewButtonWithIcon(i18n.T("btn.moveUp"), theme.MoveUpIcon(), func() { m.moveSelected(-1) })
	m.downBtn = widget.NewButtonWithIcon(i18n.T("btn.moveDown"), theme.MoveDownIcon(), func() { m.moveSelected(1) })
	m.connectBtn.Importance = widget.HighImportance
	toolbar := container.NewHBox(m.connectBtn, m.disconnectBtn, widget.NewSeparator(), newBtn, m.editBtn, m.deleteBtn,
		widget.NewSeparator(), m.upBtn, m.downBtn, layout.NewSpacer())

	m.empty = widget.NewLabelWithStyle(i18n.T("mgr.empty"), fyne.TextAlignCenter, fyne.TextStyle{})
	m.empty.Importance = widget.LowImportance
	m.bannerText = widget.NewLabel("")
	m.bannerText.Wrapping = fyne.TextWrapWord
	m.bannerText.Importance = widget.WarningImportance
	m.banner = container.NewBorder(nil, nil, widget.NewIcon(theme.WarningIcon()), nil, m.bannerText)
	m.banner.Hide()

	m.details = newDetailsView()
	m.title = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	detailPane := container.NewBorder(m.title, nil, nil, nil, container.NewVScroll(m.details.box))

	split := container.NewVSplit(container.NewStack(m.table, container.NewCenter(m.empty)), detailPane)
	split.Offset = 0.45
	hint := widget.NewLabel(i18n.T("mgr.hint"))
	hint.Importance = widget.LowImportance
	hint.SizeName = theme.SizeNameCaptionText
	top := container.NewVBox(toolbar, widget.NewSeparator(), m.banner)
	m.w.SetContent(container.NewBorder(top, hint, nil, nil, split))
	m.addShortcuts()
	m.syncSelection()
	m.refresh()
}

func (m *managerWindow) show() {
	m.visible = true
	activate()
	m.w.Show()
	m.w.RequestFocus()
	m.g.pollNow()
}

func (m *managerWindow) updateStatus(st []engine.Status) {
	if m.dragFrom >= 0 {
		// Keep showing the order being dragged; apply the new state underneath it
		m.dragOrig = st
		st = movedStatus(st, m.dragFrom, m.dragTo)
	}
	m.status = st
	if findStatus(st, m.selected) != nil {
		if m.selected == m.pending {
			m.pending = ""
		}
	} else if m.selected == "" || m.selected != m.pending {
		m.selected = ""
		if len(st) > 0 {
			m.selected = st[0].Name
		}
	}
	m.syncSelection()
	m.refresh()
}

// selectName は name を選択する (保存直後で一覧にまだ無くても、現れたときに選択される)。
func (m *managerWindow) selectName(name string) {
	m.selected, m.pending = name, name
	m.updateStatus(m.status)
}

// syncSelection は表の選択表示を m.selected に合わせる。
func (m *managerWindow) syncSelection() {
	row := -1
	for i, s := range m.status {
		if s.Name == m.selected {
			row = i
		}
	}
	if row == m.selRow {
		return
	}
	m.selRow = row
	if row < 0 {
		m.table.UnselectAll()
		return
	}
	m.table.Select(widget.TableCellID{Row: row, Col: nameCol})
}

func (m *managerWindow) refresh() {
	m.table.Refresh()
	if len(m.status) == 0 && m.g.daemonErr == nil {
		m.empty.Show()
	} else {
		m.empty.Hide()
	}
	s := findStatus(m.status, m.selected)
	m.details.update(s)
	idx := m.selectedIndex()
	setEnabled(m.upBtn, s != nil && idx > 0)
	setEnabled(m.downBtn, s != nil && idx >= 0 && idx < len(m.status)-1)
	if s == nil {
		m.title.SetText("")
		for _, b := range []*widget.Button{m.connectBtn, m.disconnectBtn, m.editBtn, m.deleteBtn} {
			b.Disable()
		}
		return
	}
	m.title.SetText(i18n.T("mgr.infoTitle", s.Name))
	m.editBtn.Enable()
	m.deleteBtn.Enable()
	if isActive(s.State) {
		m.connectBtn.Disable()
		m.disconnectBtn.Enable()
	} else {
		m.connectBtn.Enable()
		m.disconnectBtn.Disable()
	}
}

// tableCell は表のセル。クリックで行を選択し、ダブルクリックでプロパティ、右クリックで操作メニューを出す。
// (Table 既定の選択処理の代わりにセル自身がタップを受ける)
type tableCell struct {
	widget.Label
	m        *managerWindow
	row, col int
}

// handleCol is the drag handle column ("≡").
const handleCol = 0

// nameCol is the column that shows the selection highlight.
const nameCol = 1

// Cursor shows an up/down arrow over the drag handle.
func (c *tableCell) Cursor() desktop.Cursor {
	if c.col == handleCol {
		return desktop.VResizeCursor
	}
	return desktop.DefaultCursor
}

func newTableCell(m *managerWindow) *tableCell {
	c := &tableCell{m: m}
	c.Text = "placeholder-text"
	c.ExtendBaseWidget(c)
	return c
}

func (c *tableCell) Tapped(*fyne.PointEvent) { c.m.selectRow(c.row) }

// DoubleTapped は接続を切り替える (未接続なら接続、接続中・接続処理中なら切断)。
// プロパティは右クリックのメニューかツールバーから開く。
func (c *tableCell) DoubleTapped(*fyne.PointEvent) {
	c.m.selectRow(c.row)
	c.m.toggleSelected()
}

func (c *tableCell) TappedSecondary(e *fyne.PointEvent) {
	c.m.selectRow(c.row)
	c.m.showContextMenu(e.AbsolutePosition)
}

// Dragged moves the profile of this row: the table shows the new order while dragging.
func (c *tableCell) Dragged(e *fyne.DragEvent) {
	m := c.m
	if m.dragFrom < 0 {
		if c.row < 0 || c.row >= len(m.status) {
			return
		}
		m.selectRow(c.row)
		m.dragFrom, m.dragTo, m.dragDY = c.row, c.row, 0
		m.dragOrig = m.status
	}
	m.dragDY += e.Dragged.DY
	pitch := c.Size().Height + m.table.Theme().Size(theme.SizeNamePadding)
	if pitch <= 0 {
		return
	}
	to := m.dragFrom + int(math.Round(float64(m.dragDY/pitch)))
	to = max(0, min(to, len(m.dragOrig)-1))
	if to == m.dragTo {
		return
	}
	m.dragTo = to
	m.status = movedStatus(m.dragOrig, m.dragFrom, to)
	m.selRow = -1
	m.syncSelection()
	m.refresh()
}

// DragEnd saves the new order. The daemon writes it to the config file; the menu bar and
// 'resecon status' follow it.
func (c *tableCell) DragEnd() {
	m := c.m
	from, to := m.dragFrom, m.dragTo
	m.dragFrom = -1
	if from < 0 || from >= len(m.dragOrig) {
		return
	}
	if from == to {
		return
	}
	m.saveMove(m.dragOrig, from, to)
}

// moveSelected moves the selected profile up (-1) or down (+1).
func (m *managerWindow) moveSelected(delta int) {
	from := m.selectedIndex()
	to := from + delta
	if from < 0 || m.dragFrom >= 0 || to < 0 || to >= len(m.status) {
		return
	}
	m.saveMove(m.status, from, to)
}

// saveMove shows the new order at once and asks the daemon to save it. If that fails, the rows
// go back to the daemon's order and the error is shown in the window.
func (m *managerWindow) saveMove(before []engine.Status, from, to int) {
	name := before[from].Name
	m.status = movedStatus(before, from, to)
	m.selRow = -1
	m.syncSelection()
	m.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := m.g.client.MoveProfile(ctx, name, to); err != nil {
			fyne.Do(func() {
				m.updateStatus(before)
				dialog.ShowError(err, m.w)
			})
		}
	}()
}

// selectedIndex is the row of the selected profile (-1 if none).
func (m *managerWindow) selectedIndex() int {
	for i, s := range m.status {
		if s.Name == m.selected {
			return i
		}
	}
	return -1
}

// addShortcuts: Cmd+Up / Cmd+Down (Ctrl on Linux) move the selected profile, Cmd+Backspace deletes it.
func (m *managerWindow) addShortcuts() {
	c := m.w.Canvas()
	c.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyUp, Modifier: fyne.KeyModifierShortcutDefault}, func(fyne.Shortcut) { m.moveSelected(-1) })
	c.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyDown, Modifier: fyne.KeyModifierShortcutDefault}, func(fyne.Shortcut) { m.moveSelected(1) })
	c.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyBackspace, Modifier: fyne.KeyModifierShortcutDefault}, func(fyne.Shortcut) { m.remove() })
}

// setDaemonError shows or hides the "cannot reach the daemon" banner.
func (m *managerWindow) setDaemonError(err error) {
	if err == nil {
		if m.banner.Visible() {
			m.banner.Hide()
			m.refresh()
		}
		return
	}
	m.bannerText.SetText(i18n.T("mgr.noDaemon", err))
	if !m.banner.Visible() {
		m.banner.Show()
		m.refresh()
	}
}

func setEnabled(b *widget.Button, on bool) {
	if on {
		b.Enable()
	} else {
		b.Disable()
	}
}

// movedStatus returns st with the row at from moved to to.
func movedStatus(st []engine.Status, from, to int) []engine.Status {
	if from < 0 || from >= len(st) || from == to {
		return st
	}
	to = max(0, min(to, len(st)-1))
	out := make([]engine.Status, 0, len(st))
	out = append(out, st[:from]...)
	out = append(out, st[from+1:]...)
	out = append(out[:to], append([]engine.Status{st[from]}, out[to:]...)...)
	return out
}

func (m *managerWindow) selectRow(row int) {
	if row >= 0 && row < len(m.status) {
		m.table.Select(widget.TableCellID{Row: row, Col: nameCol})
	}
}

// toggleSelected は選択中の接続設定を接続、接続中なら切断する。
func (m *managerWindow) toggleSelected() {
	s := findStatus(m.status, m.selected)
	if s == nil {
		return
	}
	if isActive(s.State) {
		m.g.disconnect(s.Name)
	} else {
		m.g.connect(s.Name)
	}
}

// showContextMenu は選択中の接続設定の操作メニュー (接続/切断・プロパティ・削除) を出す。
func (m *managerWindow) showContextMenu(pos fyne.Position) {
	s := findStatus(m.status, m.selected)
	if s == nil {
		return
	}
	name := s.Name
	connect := fyne.NewMenuItem(i18n.T("btn.connect"), func() { m.g.connect(name) })
	disconnect := fyne.NewMenuItem(i18n.T("btn.disconnect"), func() { m.g.disconnect(name) })
	if isActive(s.State) {
		connect.Disabled = true
	} else {
		disconnect.Disabled = true
	}
	up := fyne.NewMenuItem(i18n.T("btn.moveUp"), func() { m.moveSelected(-1) })
	down := fyne.NewMenuItem(i18n.T("btn.moveDown"), func() { m.moveSelected(1) })
	idx := m.selectedIndex()
	up.Disabled, down.Disabled = idx <= 0, idx < 0 || idx >= len(m.status)-1
	menu := fyne.NewMenu("",
		connect,
		disconnect,
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem(i18n.T("tray.properties"), func() { m.g.openEditor(name) }),
		up,
		down,
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem(i18n.T("btn.delete")+"…", m.remove),
	)
	widget.ShowPopUpMenuAtPosition(menu, m.w.Canvas(), pos)
}

func (m *managerWindow) remove() {
	name := m.selected
	if name == "" {
		return
	}
	dialog.ShowConfirm(i18n.T("mgr.deleteTitle"), i18n.T("mgr.deleteConfirm", name), func(ok bool) {
		if !ok {
			return
		}
		// デーモンは接続の切断を待ってから応答するので、UI を止めないようバックグラウンドで送る
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := m.g.client.DeleteProfile(ctx, name); err != nil {
				fyne.Do(func() { dialog.ShowError(err, m.w) })
			}
		}()
	}, m.w)
}
