package protocol

import (
	"errors"
	"fmt"
	"strings"
)

// Status of a processed file, see parcperr.h.
const (
	statusQuit        = 2 // QUIT_TRANSFER
	statusSkipped     = 4 // FILE_SKIPPED
	statusCRC         = 5 // ERROR_CRC_FAILED
	statusUnreadable  = 6 // ERROR_READING_FILE
	statusUnwritable  = 7 // ERROR_WRITING_FILE
	statusUndeletable = 8 // ERROR_DELETING_FILE
)

func statusText(status uint16) string {
	switch status {
	case statusCRC:
		return "checksum error"
	case statusUnreadable:
		return "the server cannot read it"
	case statusUnwritable:
		return "it cannot be written"
	case statusUndeletable:
		return "the server cannot delete it"
	}
	return fmt.Sprintf("error %d", status)
}

// SkippedError lists files with a problem that did not stop the operation, the
// other files were processed. The connection is all right.
type SkippedError struct {
	Files []string
}

const maxSkippedShown = 10

func (e *SkippedError) Error() string {
	shown := e.Files
	more := ""
	if len(shown) > maxSkippedShown {
		more = fmt.Sprintf("\n... and %d more", len(shown)-maxSkippedShown)
		shown = shown[:maxSkippedShown]
	}
	return "these files had a problem:\n" + strings.Join(shown, "\n") + more
}

func (e *SkippedError) add(name, reason string) {
	e.Files = append(e.Files, name+" ("+reason+")")
}

// Collect takes over the files if err is a SkippedError. Any other error is
// returned, it ends the operation.
func (e *SkippedError) Collect(err error) error {
	var skipped *SkippedError
	if errors.As(err, &skipped) {
		e.Files = append(e.Files, skipped.Files...)
		return nil
	}
	return err
}

// Err returns nil if there was no problem.
func (e *SkippedError) Err() error {
	if len(e.Files) == 0 {
		return nil
	}
	return e
}
