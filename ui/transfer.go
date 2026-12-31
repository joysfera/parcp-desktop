package ui

import (
	"context"
	"fmt"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

type TransferDialog struct {
	dialog        *widget.PopUp
	title         *widget.Label
	fileProgress  *widget.ProgressBar
	info          *widget.Label
	totalTitle    *widget.Label
	totalProgress *widget.ProgressBar
	totalInfo     *widget.Label
	cancel        context.CancelFunc
	startTime     time.Time
	totalBytes    int64 // g_bytes
	bytesBefore   int64 // g_bytes_pos
	mu            sync.Mutex
	opLabel       string
}

func newTruncLabel(text string) *widget.Label {
	l := widget.NewLabel(text)
	l.Truncation = fyne.TextTruncateClip
	return l
}

func NewTransferDialog(parent fyne.Window, opLabel, filename string, cancel context.CancelFunc) *TransferDialog {
	t := &TransferDialog{
		title:         newTruncLabel(fmt.Sprintf("%s: %s", opLabel, filename)),
		fileProgress:  widget.NewProgressBar(),
		info:          newTruncLabel("Starting..."),
		totalTitle:    widget.NewLabel("Total progress:"),
		totalProgress: widget.NewProgressBar(),
		totalInfo:     newTruncLabel(""),
		cancel:        cancel,
		startTime:     time.Now(),
		opLabel:       opLabel,
	}
	content := container.NewVBox(
		t.title,
		t.fileProgress,
		t.info,
		t.totalTitle,
		t.totalProgress,
		t.totalInfo,
		container.NewHBox(layout.NewSpacer(), widget.NewButton("Cancel", func() {
			if t.cancel != nil { t.cancel() }
		})),
	)
	t.dialog = widget.NewModalPopUp(container.NewPadded(content), parent.Canvas())
	t.dialog.Resize(fyne.NewSize(400, 200))
	return t
}

func (t *TransferDialog) Show() { t.dialog.Show() }
func (t *TransferDialog) Hide() { t.dialog.Hide() }

// 400px dialog width, minus "Copying: " ~50px, leaves ~350px
// at ~7.5px/char ≈ 46 chars; 55 is a generous round ceiling.
const maxDisplayName = 55

// shortenName truncates a long name with "..." in the middle so both the
// beginning and ending (extension) remain visible.
func shortenName(name string, maxLen int) string {
	if len(name) <= maxLen {
		return name
	}
	left := (maxLen - 3 + 1) / 2
	right := (maxLen - 3) / 2
	return name[:left] + "..." + name[len(name)-right:]
}

func (t *TransferDialog) SetFileName(name string) {
	t.title.SetText(fmt.Sprintf("%s: %s", t.opLabel, shortenName(name, maxDisplayName)))
	t.fileProgress.SetValue(0)
	t.info.SetText("Starting...")
}

// Paused leaves time d out of the estimate of the remaining time.
func (t *TransferDialog) Paused(d time.Duration) { t.startTime = t.startTime.Add(d) }

func (t *TransferDialog) SetTotalBytes(n int64) {
	t.mu.Lock()
	t.totalBytes = n
	t.mu.Unlock()
}

func (t *TransferDialog) SetBarsVisible(v bool) {
	if v {
		t.fileProgress.Show()
		t.totalTitle.Show()
		t.totalProgress.Show()
		t.totalInfo.Show()
	} else {
		t.fileProgress.Hide()
		t.totalTitle.Hide()
		t.totalProgress.Hide()
		t.totalInfo.Hide()
	}
}

// Update matches shell.c update_copyinfo: file progress bar + total progress + ETA.
func (t *TransferDialog) Update(fileDone, fileTotal int64) {
	if fileTotal > 0 {
		t.fileProgress.SetValue(float64(fileDone) / float64(fileTotal))
	}
	percent := float64(0)
	if fileTotal > 0 {
		percent = float64(fileDone) * 100 / float64(fileTotal)
	}
	t.info.SetText(fmt.Sprintf("%s / %s (%.0f%%)", formatSize(fileDone), formatSize(fileTotal), percent))

	t.mu.Lock()
	totalBytes := t.totalBytes
	bytesBefore := t.bytesBefore
	if fileDone == fileTotal && fileTotal > 0 {
		t.bytesBefore += fileTotal
	}
	t.mu.Unlock()

	if totalBytes <= 0 {
		return
	}
	batchDone := bytesBefore + fileDone
	t.totalProgress.SetValue(float64(batchDone) / float64(totalBytes))
	pct := float64(batchDone) * 100 / float64(totalBytes)
	elapsed := time.Since(t.startTime).Seconds()
	if elapsed <= 0 || batchDone <= 0 {
		t.totalInfo.SetText(fmt.Sprintf("%s / %s (%.0f%%)", formatSize(batchDone), formatSize(totalBytes), pct))
		return
	}
	remaining := time.Duration(float64(totalBytes-batchDone)/(float64(batchDone)/elapsed)) * time.Second
	t.totalInfo.SetText(fmt.Sprintf("%s / %s (%.0f%%) - %s",
		formatSize(batchDone), formatSize(totalBytes), pct, fmtDuration(remaining)))
}

func fmtDuration(d time.Duration) string {
	s := int(d.Seconds())
	if s < 0 { s = 0 }
	days := s / (3600 * 24)
	if days > 0 { return fmt.Sprintf("%d days", days) }
	h := s / 3600
	if h > 0 { return fmt.Sprintf("%d:%02d:%02d", h, (s%3600)/60, s%60) }
	m := (s % 3600) / 60
	if m > 0 { return fmt.Sprintf("%d:%02d", m, s%60) }
	return fmt.Sprintf("%d secs", s)
}
