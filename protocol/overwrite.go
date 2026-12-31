package protocol

import "time"

// OverwriteQuestion describes a file that exists on the receiving side.
type OverwriteQuestion struct {
	Name    string // on the server
	NewSize int64
	NewTime time.Time
	// The existing file. The server does not tell this when uploading.
	OldSize int64
	OldTime time.Time
	Upload  bool
}

type OverwriteAnswer int

const (
	OverwriteSkip OverwriteAnswer = iota
	OverwriteYes
	OverwriteQuit // skips the file and ends the transfer
)

// ask is C q_overwrite().
func (p *Parameters) ask(q OverwriteQuestion) OverwriteAnswer {
	if p.AskOverwrite == nil {
		return OverwriteSkip
	}
	return p.AskOverwrite(q)
}
