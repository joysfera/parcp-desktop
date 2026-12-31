package ui

import (
	"fmt"
	"log"
	"strconv"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/config"
	"github.com/joysfera/parcp-desktop/protocol"
)

func (s *AppState) showSettingsDialog() {
	cfg := *s.cfg

	// --- Display tab ---
	showSize := widget.NewCheck("Size", func(v bool) { cfg.UI.ShowSize = v })
	showSize.SetChecked(cfg.UI.ShowSize)
	showDate := widget.NewCheck("Date", func(v bool) { cfg.UI.ShowDate = v })
	showDate.SetChecked(cfg.UI.ShowDate)
	showHidden := widget.NewCheck("Show hidden files", func(v bool) { cfg.UI.ShowHidden = v })
	showHidden.SetChecked(cfg.UI.ShowHidden)
	preserveCase := widget.NewCheck("Preserve case", func(v bool) { cfg.UI.PreserveCase = v })
	preserveCase.SetChecked(cfg.UI.PreserveCase)

	showTime := widget.NewCheck("Show time", func(v bool) { cfg.UI.ShowTime = v })
	showTime.SetChecked(cfg.UI.ShowTime)

	displayTab := container.NewVBox(showSize, showDate, showTime, showHidden, preserveCase)

	// --- Sorting tab ---
	sortSelect := widget.NewSelect([]string{"Name", "Extension", "Date", "Size", "Unsorted"}, func(s string) {
		switch s {
		case "Name":
			cfg.UI.SortMode = "name"
		case "Extension":
			cfg.UI.SortMode = "ext"
		case "Date":
			cfg.UI.SortMode = "date"
		case "Size":
			cfg.UI.SortMode = "size"
		case "Unsorted":
			cfg.UI.SortMode = "unsorted"
		}
	})
	// map current value to display label
	curSortLabel := "Name"
	switch cfg.UI.SortMode {
	case "ext":
		curSortLabel = "Extension"
	case "date":
		curSortLabel = "Date"
	case "size":
		curSortLabel = "Size"
	case "unsorted":
		curSortLabel = "Unsorted"
	}
	sortSelect.SetSelected(curSortLabel)

	sortReverse := widget.NewCheck("Reverse order", func(v bool) { cfg.UI.SortReverse = v })
	sortReverse.SetChecked(cfg.UI.SortReverse)

	sortCase := widget.NewCheck("Case sensitive sort", func(v bool) { cfg.UI.SortCase = v })
	sortCase.SetChecked(cfg.UI.SortCase)

	sortingTab := container.NewVBox(sortSelect, sortReverse, sortCase)

	// --- Transfer tab ---
	blockSizeEntry := widget.NewEntry()
	blockSizeEntry.SetText(strconv.FormatUint(uint64(cfg.Transfer.BlockSizeKB), 10))
	blockSizeEntry.Validator = func(s string) error {
		v, err := strconv.ParseUint(s, 10, 32)
		if err != nil || v == 0 {
			return fmt.Errorf("invalid number")
		}
		return nil
	}

	dirbufEntry := widget.NewEntry()
	dirbufEntry.SetText(strconv.Itoa(min(int(cfg.Transfer.DirbufLines), protocol.MAX_REMOTE_LINES)))
	dirbufEntry.Validator = func(s string) error {
		v, err := strconv.ParseUint(s, 10, 16)
		if err != nil || v == 0 || v > protocol.MAX_REMOTE_LINES {
			return fmt.Errorf("must be 1 to %d", protocol.MAX_REMOTE_LINES)
		}
		return nil
	}

	checksum := widget.NewCheck("Control checksum", func(v bool) { cfg.Transfer.Checksum = v })
	checksum.SetChecked(cfg.Transfer.Checksum)
	keepTS := widget.NewCheck("Keep timestamp", func(v bool) { cfg.Transfer.KeepTimestamp = v })
	keepTS.SetChecked(cfg.Transfer.KeepTimestamp)
	keepAttr := widget.NewCheck("Keep attributes", func(v bool) { cfg.Transfer.KeepAttribs = v })
	keepAttr.SetChecked(cfg.Transfer.KeepAttribs)
	caseSens := widget.NewCheck("Case sensitive matching", func(v bool) { cfg.Transfer.CaseSensitive = v })
	caseSens.SetChecked(cfg.Transfer.CaseSensitive)
	archMode := widget.NewCheck("Archive mode", func(v bool) { cfg.Transfer.ArchiveMode = v })
	archMode.SetChecked(cfg.Transfer.ArchiveMode)
	checkInfo := widget.NewCheck("Collect info on server", func(v bool) { cfg.Transfer.CheckInfo = v })
	checkInfo.SetChecked(cfg.Transfer.CheckInfo)

	overOlderMap := map[string]byte{"Skip": 'S', "Replace": 'R', "Ask": 'A'}
	overOlderLabels := []string{"Skip", "Replace", "Ask"}
	curOverOlder := "Replace"
	for k, v := range overOlderMap {
		if v == cfg.Transfer.OverOlder {
			curOverOlder = k
		}
	}
	overOlder := widget.NewRadioGroup(overOlderLabels, func(s string) {
		if v, ok := overOlderMap[s]; ok {
			cfg.Transfer.OverOlder = v
		}
	})
	overOlder.SetSelected(curOverOlder)

	overNewerMap := map[string]byte{"Skip": 'S', "Replace": 'R', "Ask": 'A'}
	curOverNewer := "Replace"
	for k, v := range overNewerMap {
		if v == cfg.Transfer.OverNewer {
			curOverNewer = k
		}
	}
	overNewer := widget.NewRadioGroup(overOlderLabels, func(s string) {
		if v, ok := overNewerMap[s]; ok {
			cfg.Transfer.OverNewer = v
		}
	})
	overNewer.SetSelected(curOverNewer)

	transferForm := widget.NewForm(
		widget.NewFormItem("Block size (kB)", blockSizeEntry),
		widget.NewFormItem("Directory lines", dirbufEntry),
	)
	transferTab := container.NewVBox(transferForm, checksum, keepTS, keepAttr, caseSens, archMode, checkInfo,
		widget.NewLabel("Overwrite older:"), overOlder,
		widget.NewLabel("Overwrite newer:"), overNewer)
	transferScroll := container.NewScroll(transferTab)

	// --- Confirm tab ---
	confCopy := widget.NewCheck("Confirm copy", func(v bool) { cfg.Confirm.Copy = v })
	confCopy.SetChecked(cfg.Confirm.Copy)
	confMove := widget.NewCheck("Confirm move", func(v bool) { cfg.Confirm.Move = v })
	confMove.SetChecked(cfg.Confirm.Move)
	confDel := widget.NewCheck("Confirm delete", func(v bool) { cfg.Confirm.Delete = v })
	confDel.SetChecked(cfg.Confirm.Delete)
	confirmTab := container.NewVBox(confCopy, confMove, confDel)

	// --- External tab ---
	viewerEntry := widget.NewEntry()
	viewerEntry.SetPlaceHolder("the internal viewer")
	viewerEntry.SetText(cfg.External.ViewerPath)
	editorEntry := widget.NewEntry()
	editorEntry.SetPlaceHolder("a text editor of this system")
	editorEntry.SetText(cfg.External.EditorPath)
	tempEntry := widget.NewEntry()
	tempEntry.SetPlaceHolder("the temporary directory of this system")
	tempEntry.SetText(cfg.External.TempPath)

	externalForm := widget.NewForm(
		widget.NewFormItem("Viewer", viewerEntry),
		widget.NewFormItem("Editor", editorEntry),
		widget.NewFormItem("Temp dir", tempEntry),
	)
	externalTab := container.NewVBox(externalForm)

	// --- Assemble ---
	tabs := container.NewAppTabs(
		container.NewTabItem("Display", container.NewPadded(displayTab)),
		container.NewTabItem("Sorting", container.NewPadded(sortingTab)),
		container.NewTabItem("Transfer", container.NewPadded(transferScroll)),
		container.NewTabItem("Confirm", container.NewPadded(confirmTab)),
		container.NewTabItem("External", container.NewPadded(externalTab)),
	)

	dlg := dialog.NewCustomConfirm("Settings", "Save", "Cancel", tabs, func(saved bool) {
		if !saved {
			return
		}
		// parse numeric fields from entries
		if v, err := strconv.ParseUint(blockSizeEntry.Text, 10, 32); err == nil && v > 0 {
			cfg.Transfer.BlockSizeKB = uint32(v)
		}
		if v, err := strconv.ParseUint(dirbufEntry.Text, 10, 16); err == nil && v > 0 {
			cfg.Transfer.DirbufLines = uint16(min(v, protocol.MAX_REMOTE_LINES))
		}
		cfg.External = config.ExternalConfig{
			ViewerPath: viewerEntry.Text,
			EditorPath: editorEntry.Text,
			TempPath:   tempEntry.Text,
		}

		s.cfg = &cfg
		if err := config.Save(s.cfg); err != nil {
			log.Printf("save config: %v", err)
		}

		// apply UI settings to both panels
		for _, p := range []*FilePanel{s.left, s.right} {
			p.showSize = s.cfg.UI.ShowSize
			p.showDate = s.cfg.UI.ShowDate
			p.showTime = s.cfg.UI.ShowTime
			p.sortAsc = !s.cfg.UI.SortReverse
			p.sortBy = sortModeFromConfig(s.cfg.UI.SortMode)
			p.sortCase = s.cfg.UI.SortCase
			p.buildRows()
			p.updateFooter()
		}

		if s.conn != nil {
			_ = protocol.SendParameters(s.conn, s.transferParams())
		}
	}, s.w)
	dlg.Resize(fyne.NewSize(640, 520))
	dlg.Show()
}
