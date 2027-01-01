package ui

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

type SortMode int

const (
	SortName SortMode = iota
	SortExt
	SortSize
	SortDate
	SortUnsorted
)

type panelHeaderWidget struct {
	widget.BaseWidget
	title  string
	bg     *canvas.Rectangle
	label  *widget.Label
	onTap  func()
	active bool
}

var _ fyne.Tappable = (*panelHeaderWidget)(nil)

func newPanelHeader(title string, onTap func()) *panelHeaderWidget {
	h := &panelHeaderWidget{
		title: title,
		bg:    canvas.NewRectangle(theme.InputBackgroundColor()),
		onTap: onTap,
	}
	h.ExtendBaseWidget(h)
	return h
}

func (h *panelHeaderWidget) Tapped(ev *fyne.PointEvent) {
	if h.onTap != nil {
		h.onTap()
	}
}

func (h *panelHeaderWidget) SetActive(active bool) {
	h.active = active
	if active {
		h.bg.FillColor = theme.PrimaryColor()
	} else {
		h.bg.FillColor = theme.InputBackgroundColor()
	}
	h.bg.Refresh()
}

func (h *panelHeaderWidget) CreateRenderer() fyne.WidgetRenderer {
	if h.label == nil {
		h.label = widget.NewLabelWithStyle(h.title, fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	}
	return widget.NewSimpleRenderer(container.NewStack(h.bg, h.label))
}

type fileRow struct {
	widget.BaseWidget
	id          int
	bg          *canvas.Rectangle
	icon        *widget.Icon
	name        *widget.Label
	size        *widget.Label
	date        *widget.Label
	onSingleTap func(int)
	onDoubleTap func(int)
	showSize    bool
	showDate    bool
	layout      *fileRowLayout
}

var _ fyne.DoubleTappable = (*fileRow)(nil)

func newFileRow(id int, entry protocol.DirEntry, onSingle, onDouble func(int)) *fileRow {
	nameL := widget.NewLabel(entry.Name)
	nameL.Wrapping = fyne.TextTruncate

	sizeL := widget.NewLabel("")
	sizeL.Alignment = fyne.TextAlignTrailing

	dateL := widget.NewLabel("")
	dateL.Alignment = fyne.TextAlignTrailing

	lay := &fileRowLayout{showSize: true, showDate: true}
	r := &fileRow{
		id:          id,
		bg:          canvas.NewRectangle(color.Transparent),
		icon:        widget.NewIcon(theme.DocumentIcon()),
		name:        nameL,
		size:        sizeL,
		date:        dateL,
		onSingleTap: onSingle,
		onDoubleTap: onDouble,
		showSize:    true,
		showDate:    true,
		layout:      lay,
	}
	r.ExtendBaseWidget(r)
	return r
}

func (r *fileRow) Tapped(ev *fyne.PointEvent) {
	if r.onSingleTap != nil {
		r.onSingleTap(r.id)
	}
}

func (r *fileRow) DoubleTapped(ev *fyne.PointEvent) {
	if r.onDoubleTap != nil {
		r.onDoubleTap(r.id)
	}
}

func (r *fileRow) TappedSecondary(ev *fyne.PointEvent) {}

func (r *fileRow) CreateRenderer() fyne.WidgetRenderer {
	c := container.New(r.layout, r.bg, r.icon, r.name, r.size, r.date)
	return widget.NewSimpleRenderer(c)
}

func (r *fileRow) update(id int, entry protocol.DirEntry, cursor int, selection map[int]bool, showSize, showDate, showTime bool, showCursor bool, maxNameLen int) {
	r.id = id
	r.showSize = showSize
	r.showDate = showDate
	r.layout.showSize = showSize
	r.layout.showDate = showDate
	if entry.IsDir {
		r.icon.SetResource(theme.FolderIcon())
	} else {
		r.icon.SetResource(theme.FileIcon())
	}
	if maxNameLen < 10 {
		maxNameLen = 10
	}
	r.name.SetText(shortenName(entry.Name, maxNameLen))
	if entry.IsDir {
		r.size.SetText("<DIR>")
	} else if showSize {
		r.size.SetText(formatSize(entry.Size))
	} else {
		r.size.SetText("")
	}
	if showDate {
		d := entry.Date
		if !showTime && len(d) > 10 {
			d = strings.TrimRight(d[:10], " ")
		}
		r.date.SetText(d)
	} else {
		r.date.SetText("")
	}

	// Clear visual states:
	// - Blue fill = selected
	// - Yellow border = keyboard cursor / focus (only when panel has showCursor)
	// - Blue fill + yellow border = selected AND under cursor (clearly shows both)
	cursorBorder := color.NRGBA{R: 255, G: 180, B: 0, A: 255}

	if id == cursor && selection[id] {
		if showCursor {
			r.bg.FillColor = color.NRGBA{R: 100, G: 149, B: 237, A: 65}
			r.bg.StrokeColor = cursorBorder
			r.bg.StrokeWidth = 2
		} else {
			r.bg.FillColor = color.NRGBA{R: 100, G: 149, B: 237, A: 50}
			r.bg.StrokeColor = color.Transparent
			r.bg.StrokeWidth = 0
		}
	} else if id == cursor {
		if showCursor {
			r.bg.FillColor = color.NRGBA{R: 255, G: 255, B: 0, A: 45}
			r.bg.StrokeColor = cursorBorder
			r.bg.StrokeWidth = 2
		} else {
			r.bg.FillColor = color.Transparent
			r.bg.StrokeColor = color.Transparent
			r.bg.StrokeWidth = 0
		}
	} else if selection[id] {
		r.bg.FillColor = color.NRGBA{R: 100, G: 149, B: 237, A: 50}
		r.bg.StrokeColor = color.Transparent
		r.bg.StrokeWidth = 0
	} else {
		r.bg.FillColor = color.Transparent
		r.bg.StrokeColor = color.Transparent
		r.bg.StrokeWidth = 0
	}
	r.bg.Refresh()
}

type FilePanel struct {
	widget.BaseWidget
	path      string
	entries   []protocol.DirEntry
	displayed []protocol.DirEntry
	cursor    int
	selection map[int]bool
	sortBy    SortMode
	sortAsc   bool
	showSize  bool
	showDate  bool
	showTime  bool
	sortCase  bool
	remote     bool
	showCursor bool
	remoteSummary string

	onEnterDir       func(string)
	onActivate       func()
	onFocusRequested func()

	scroll      *container.Scroll
	rowContent  *fyne.Container
	placeholder *fyne.Container // in the middle of an empty panel
	rows        []*fileRow
	titleHeader *panelHeaderWidget
	pathEdit    *widget.Entry
	footerLabel *widget.Label

	nameColWidth float32
}

type fileRowLayout struct {
	showSize bool
	showDate bool
}

const (
	iconColW     float32 = 24
	sizeColW     float32 = 80
	dateColW     float32 = 130
	minNameW     float32 = 60
	avgCharWidth float32 = 7.5
)

func (f *fileRowLayout) effectiveColW() (sizeW, dateW float32) {
	if f.showSize {
		sizeW = sizeColW
	}
	if f.showDate {
		dateW = dateColW
	}
	return
}

func (f *fileRowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	sizeW, dateW := f.effectiveColW()
	w := iconColW + minNameW + sizeW + dateW
	h := float32(0)
	for _, o := range objects {
		ch := o.MinSize().Height
		if ch > h {
			h = ch
		}
	}
	return fyne.NewSize(w, h)
}

func (f *fileRowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) < 5 {
		return
	}
	objects[0].Resize(size)
	objects[0].Move(fyne.NewPos(0, 0))

	x := float32(0)
	objects[1].Resize(fyne.NewSize(iconColW, size.Height))
	objects[1].Move(fyne.NewPos(x, 0))
	x += iconColW

	sizeW, dateW := f.effectiveColW()
	nameW := size.Width - iconColW - sizeW - dateW
	if nameW < minNameW {
		nameW = minNameW
	}
	objects[2].Resize(fyne.NewSize(nameW, size.Height))
	objects[2].Move(fyne.NewPos(x, 0))
	x += nameW

	objects[3].Resize(fyne.NewSize(sizeW, size.Height))
	objects[3].Move(fyne.NewPos(x, 0))
	x += sizeW

	objects[4].Resize(fyne.NewSize(dateW, size.Height))
	objects[4].Move(fyne.NewPos(x, 0))
}

func NewFilePanel(remote bool) *FilePanel {
	p := &FilePanel{
		remote:       remote,
		selection:    make(map[int]bool),
		sortBy:       SortName,
		sortAsc:      true,
		showSize:     true,
		showDate:     true,
		nameColWidth: 300,
	}

	label := "Client"
	if remote {
		label = "Server"
	}
	p.titleHeader = newPanelHeader(label, func() {
		if p.onActivate != nil {
			p.onActivate()
		}
	})
	p.pathEdit = widget.NewEntry()
	p.pathEdit.SetText("/")
	p.pathEdit.OnSubmitted = func(s string) {
		// first, as the directory of the server is opened in the background
		if p.onFocusRequested != nil {
			p.onFocusRequested()
		}
		if p.onEnterDir != nil {
			p.onEnterDir(s)
		}
	}

	p.placeholder = container.NewCenter()
	p.rowContent = container.NewVBox()
	p.scroll = container.NewScroll(p.rowContent)
	p.footerLabel = widget.NewLabel("")

	p.ExtendBaseWidget(p)
	return p
}

func (p *FilePanel) buildRows() {
	for len(p.rows) < len(p.displayed) {
		i := len(p.rows)
		row := newFileRow(i, p.displayed[i], func(id int) {
			p.handleSingleTap(id)
		}, func(id int) {
			p.handleDoubleTap(id)
		})
		p.rows = append(p.rows, row)
		p.rowContent.Add(row)
	}
	for len(p.rows) > len(p.displayed) {
		last := p.rows[len(p.rows)-1]
		p.rowContent.Remove(last)
		p.rows = p.rows[:len(p.rows)-1]
	}
	maxNameLen := int(p.nameColWidth / avgCharWidth)
	for i, entry := range p.displayed {
		p.rows[i].update(i, entry, p.cursor, p.selection, p.showSize, p.showDate, p.showTime, p.showCursor, maxNameLen)
	}
	if p.scroll != nil {
		p.scroll.Offset.Y = 0
		p.scroll.Refresh()
	}
}

func (p *FilePanel) handleSingleTap(id int) {
	p.cursor = id
	if id >= 0 && id < len(p.displayed) {
		p.selection[id] = !p.selection[id]
		p.updateRows()
	}
	if p.onFocusRequested != nil {
		p.onFocusRequested()
	}
}

func (p *FilePanel) handleDoubleTap(id int) {
	p.cursor = id
	// first, as the directory of the server is opened in the background
	if p.onFocusRequested != nil {
		p.onFocusRequested()
	}
	if id >= 0 && id < len(p.displayed) {
		if p.displayed[id].IsDir {
			if p.onEnterDir != nil {
				p.onEnterDir(p.childPath(p.displayed[id].Name))
			}
		} else {
			p.selection[id] = !p.selection[id]
			p.updateRows()
		}
	}
}

func (p *FilePanel) updateRows() {
	maxNameLen := int(p.nameColWidth / avgCharWidth)
	for i, entry := range p.displayed {
		if i < len(p.rows) {
			p.rows[i].update(i, entry, p.cursor, p.selection, p.showSize, p.showDate, p.showTime, p.showCursor, maxNameLen)
		}
	}
	p.updateFooter()
}

func (p *FilePanel) Resize(size fyne.Size) {
	p.BaseWidget.Resize(size)
	nw := size.Width - iconColW
	if p.showSize {
		nw -= sizeColW
	}
	if p.showDate {
		nw -= dateColW
	}
	if nw < minNameW {
		nw = minNameW
	}
	p.nameColWidth = nw
}

func (p *FilePanel) scrollToCursor() {
	if len(p.rows) == 0 || p.cursor < 0 || p.cursor >= len(p.rows) {
		return
	}
	curTop := p.rows[p.cursor].Position().Y
	rowH := p.rows[p.cursor].MinSize().Height
	if rowH <= 0 {
		return
	}
	curBot := curTop + rowH
	viewH := p.scroll.Size().Height
	offY := p.scroll.Offset.Y

	if curTop >= offY-rowH && curBot <= offY+viewH+rowH {
		return
	}

	targetY := curTop - 2*rowH
	if targetY < 0 {
		targetY = 0
	}

	contentH := p.rowContent.MinSize().Height
	maxY := contentH - viewH
	if maxY < 0 {
		maxY = 0
	}
	if targetY > maxY {
		targetY = maxY
	}

	p.scroll.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.Delta{DY: offY - targetY}})
}

// SetCursorByName positions the cursor on the first entry matching name.
func (p *FilePanel) SetCursorByName(name string) {
	for i, e := range p.displayed {
		// the letters of drives may be in lower case in the list
		if e.Name == name || p.path == drivesPath && strings.EqualFold(e.Name, name) {
			p.cursor = i
			p.updateRows()
			p.scrollToCursor()
			return
		}
	}
}

func (p *FilePanel) SetEntries(path string, entries []protocol.DirEntry) {
	if path != p.path {
		p.selection = make(map[int]bool)
		p.cursor = 0
	}
	p.path = path
	p.pathEdit.SetText(path)
	p.entries = entries
	p.sortEntries()
	p.buildRows()
	p.updateFooter()
}

// Clear returns the panel to its initial empty state, without even "..".
func (p *FilePanel) Clear() {
	p.selection = make(map[int]bool)
	p.cursor = 0
	p.path = ""
	p.pathEdit.SetText("/")
	p.entries = nil
	p.displayed = nil
	p.remoteSummary = ""
	p.buildRows()
	p.updateFooter()
}

func (p *FilePanel) SetRemoteSummary(s string) {
	p.remoteSummary = s
	p.updateFooter()
}

func (p *FilePanel) SetPath(path string) {
	if path != p.path {
		p.selection = make(map[int]bool)
		p.cursor = 0
	}
	p.path = path
	p.pathEdit.SetText(path)
	p.updateFooter()
}



func (p *FilePanel) CurrentPath() string {
	return p.path
}

func (p *FilePanel) sortEntries() {
	p.displayed = make([]protocol.DirEntry, len(p.entries))
	copy(p.displayed, p.entries)

	parentIdx := -1
	for i, e := range p.displayed {
		if e.Name == ".." {
			parentIdx = i
			break
		}
	}
	if parentIdx >= 0 {
		p.displayed = append(p.displayed[:parentIdx], p.displayed[parentIdx+1:]...)
	}

	less := func(a, b string) bool {
		if p.sortCase {
			return a < b
		}
		return strings.ToLower(a) < strings.ToLower(b)
	}
	sort.SliceStable(p.displayed, func(i, j int) bool {
		a, b := &p.displayed[i], &p.displayed[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		var cmp bool
		switch p.sortBy {
		case SortName:
			cmp = less(a.Name, b.Name)
		case SortExt:
			extA := extKey(a.Name)
			extB := extKey(b.Name)
			if extA == extB {
				cmp = less(a.Name, b.Name)
			} else {
				cmp = extA < extB
			}
		case SortSize:
			cmp = a.Size < b.Size
		case SortDate:
			cmp = a.Date < b.Date
		default:
			cmp = less(a.Name, b.Name)
		}
		if !p.sortAsc {
			return !cmp
		}
		return cmp
	})

	if p.path != drivesPath {
		parent := protocol.DirEntry{Name: "..", IsDir: true}
		p.displayed = append([]protocol.DirEntry{parent}, p.displayed...)
	}

	if p.cursor >= len(p.displayed) {
		p.cursor = 0
	}
}

// sortModeFromConfig converts a config sort-mode string to a SortMode value.
func sortModeFromConfig(s string) SortMode {
	switch s {
	case "ext":
		return SortExt
	case "date":
		return SortDate
	case "size":
		return SortSize
	case "unsorted":
		return SortUnsorted
	default:
		return SortName
	}
}

// extKey returns the lowercased extension (including dot) for sorting by extension.
// Files without an extension get an empty key; hidden files (starting with '.') are
// sorted using the entire name as extension.
func extKey(name string) string {
	if name == "" || name[0] != '.' {
		if i := strings.LastIndex(name, "."); i >= 0 {
			return strings.ToLower(name[i:])
		}
	}
	return strings.ToLower(name)
}

func (p *FilePanel) ActivateCurrent() {
	cur := p.CursorEntry()
	if cur == nil {
		return
	}
	if cur.IsDir && p.onEnterDir != nil {
		target := p.childPath(cur.Name)
		p.onEnterDir(target)
	}
}

func (p *FilePanel) CursorUp() {
	if p.cursor > 0 {
		p.cursor--
		p.updateRows()
		p.scrollToCursor()
	}
}

func (p *FilePanel) CursorDown() {
	if p.cursor < len(p.displayed)-1 {
		p.cursor++
		p.updateRows()
		p.scrollToCursor()
	}
}

func (p *FilePanel) PageUp() {
	rowH := float32(0)
	if len(p.rows) > 0 {
		rowH = p.rows[0].MinSize().Height
	}
	if rowH <= 0 {
		return
	}
	visible := int(p.scroll.Size().Height / rowH)
	if visible < 1 {
		visible = 1
	}
	p.cursor -= visible
	if p.cursor < 0 {
		p.cursor = 0
	}
	p.updateRows()
	p.scrollToCursor()
}

func (p *FilePanel) PageDown() {
	rowH := float32(0)
	if len(p.rows) > 0 {
		rowH = p.rows[0].MinSize().Height
	}
	if rowH <= 0 {
		return
	}
	visible := int(p.scroll.Size().Height / rowH)
	if visible < 1 {
		visible = 1
	}
	p.cursor += visible
	if p.cursor >= len(p.displayed) {
		p.cursor = len(p.displayed) - 1
	}
	p.updateRows()
	p.scrollToCursor()
}

func (p *FilePanel) LocateEntry(prefix string, caseSensitive bool) int {
	if prefix == "" {
		return -1
	}
	if !caseSensitive {
		prefix = strings.ToLower(prefix)
	}
	for i, e := range p.displayed {
		name := e.Name
		if !caseSensitive {
			name = strings.ToLower(name)
		}
		if strings.HasPrefix(name, prefix) {
			return i
		}
	}
	return -1
}

func (p *FilePanel) CursorToFirst() {
	if len(p.displayed) > 0 {
		p.cursor = 0
		p.updateRows()
		p.scrollToCursor()
	}
}

func (p *FilePanel) CursorToLast() {
	if len(p.displayed) > 0 {
		p.cursor = len(p.displayed) - 1
		p.updateRows()
		p.scrollToCursor()
	}
}

func (p *FilePanel) moveCursorDown() {
	if p.cursor < len(p.displayed)-1 {
		p.cursor++
		p.updateRows()
		p.scrollToCursor()
	}
}

func (p *FilePanel) ToggleSelect() {
	if p.displayed[p.cursor].Name != ".." {
		p.selection[p.cursor] = !p.selection[p.cursor]
	}
	p.updateRows()
	p.moveCursorDown()
}

func (p *FilePanel) SelectAll() {
	for i := range p.displayed {
		if p.displayed[i].Name != ".." {
			p.selection[i] = true
		}
	}
	p.updateRows()
	p.updateFooter()
}

func (p *FilePanel) SelectNone() {
	p.selection = make(map[int]bool)
	p.updateRows()
	p.updateFooter()
}

func (p *FilePanel) InvertSelection() {
	for i := range p.displayed {
		if p.displayed[i].Name != ".." {
			p.selection[i] = !p.selection[i]
		}
	}
	p.updateRows()
	p.updateFooter()
}

func (p *FilePanel) SelectedEntries() []protocol.DirEntry {
	var sel []protocol.DirEntry
	for i, e := range p.displayed {
		if p.selection[i] {
			sel = append(sel, e)
		}
	}
	return sel
}

func (p *FilePanel) CursorEntry() *protocol.DirEntry {
	if p.cursor >= 0 && p.cursor < len(p.displayed) {
		return &p.displayed[p.cursor]
	}
	return nil
}

func (p *FilePanel) SetActive(active bool) {
	p.titleHeader.SetActive(active)
}

func (p *FilePanel) CreateRenderer() fyne.WidgetRenderer {
	content := container.NewBorder(
		container.NewVBox(p.titleHeader, p.pathEdit),
		p.footerLabel, nil, nil,
		container.NewStack(p.scroll, p.placeholder),
	)
	return widget.NewSimpleRenderer(content)
}

func formatSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	if size < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(size)/1024)
	}
	if size < 1024*1024*1024 {
		return fmt.Sprintf("%.1f MB", float64(size)/(1024*1024))
	}
	return fmt.Sprintf("%.1f GB", float64(size)/(1024*1024*1024))
}

func (p *FilePanel) selectedSummary() (int64, int) {
	var total int64
	cnt := 0
	for i, e := range p.displayed {
		if p.selection[i] && e.Name != ".." {
			total += e.Size
			cnt++
		}
	}
	return total, cnt
}

func (p *FilePanel) allSummary() (int64, int) {
	var total int64
	cnt := 0
	for _, e := range p.displayed {
		if e.Name != ".." {
			total += e.Size
			cnt++
		}
	}
	return total, cnt
}

func (p *FilePanel) updateFooter() {
	if p.footerLabel == nil {
		return
	}
	if p.path == drivesPath {
		p.footerLabel.SetText(fmt.Sprintf("%d drives", len(p.displayed)))
		return
	}
	if selTotal, selCnt := p.selectedSummary(); selCnt > 0 {
		p.footerLabel.SetText(fmt.Sprintf("%s in %d selected files", formatSize(selTotal), selCnt))
		return
	}
	if p.remote && p.remoteSummary != "" {
		s := strings.TrimRight(p.remoteSummary, "\n")
		i := len(s) - 1
		if i < 0 {
			i = 0
		}
		p.footerLabel.SetText(s)
		return
	}
	// nothing selected: "XX kB in Y files, Z MB free"
	total, cnt := p.allSummary()
	free := p.freeSpace()
	if free >= 0 {
		p.footerLabel.SetText(fmt.Sprintf("%s in %d files, %s free", formatSize(total), cnt, formatSize(free)))
	} else {
		p.footerLabel.SetText(fmt.Sprintf("%s in %d files", formatSize(total), cnt))
	}
}

func (p *FilePanel) freeSpace() int64 {
	if p.remote {
		return -1 // no protocol to obtain it; rely on the summary line inside the M_DIR payload
	}
	return diskFree(p.path)
}

func ListLocalDir(path string) ([]protocol.DirEntry, error) {
	if path == drivesPath {
		var result []protocol.DirEntry
		for _, name := range localDrives() {
			result = append(result, protocol.DirEntry{Name: name, IsDir: true})
		}
		if len(result) == 0 {
			return nil, fmt.Errorf("no drives found")
		}
		return result, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	entries, err := f.Readdir(-1)
	if err != nil {
		return nil, err
	}

	var result []protocol.DirEntry
	for _, e := range entries {
		name := e.Name()
		if e.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			if target, err := os.Stat(filepath.Join(path, name)); err == nil {
				e = target
			}
		}
		entry := protocol.DirEntry{
			Name:  name,
			Size:  e.Size(),
			IsDir: e.IsDir(),
			Date:  e.ModTime().Format("2006/01/02 15:04"),
		}
		result = append(result, entry)
	}
	return result, nil
}
