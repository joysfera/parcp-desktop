package protocol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func answering(a OverwriteAnswer, asked *[]OverwriteQuestion) *Parameters {
	par := params()
	par.OverOlder, par.OverNewer = 'A', 'A'
	par.AskOverwrite = func(q OverwriteQuestion) OverwriteAnswer {
		*asked = append(*asked, q)
		return a
	}
	return par
}

func TestAskWhenSending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "A")
	writeFile(t, path, "hello", time.Unix(1000, 0))
	stat, _ := os.Stat(path)
	start := []any{M_PSTART, M_PUT, "A", uint32(5), uint32(1000), uint32(stat.Mode().Perm())}
	for _, c := range []struct {
		name   string
		answer OverwriteAnswer
		server []any
		client []any
		ok     bool
		err    error
	}{
		{"overwrite", OverwriteYes, []any{M_OK, uint32(5), M_OK}, []any{M_OK, uint32(5), []byte("hello"), M_PEND}, true, nil},
		{"skip", OverwriteSkip, nil, []any{M_OSKIP, M_PEND}, false, nil},
		{"quit", OverwriteQuit, nil, []any{M_OQUIT, M_PEND}, false, context.Canceled},
	} {
		var asked []OverwriteQuestion
		p, s := connect(append([]any{echo("A"), M_OASK}, c.server...)...)
		ok, err := p.SendFile(path, "A", answering(c.answer, &asked), false, nil, nil)
		if ok != c.ok || !errors.Is(err, c.err) {
			t.Errorf("%s: got %v %v", c.name, ok, err)
		}
		s.check(t, append(append([]any{}, start...), c.client...)...)
		// The server may be slow with checking the file (2 bytes were read
		// before that) and with creating it (4 bytes).
		if c.answer == OverwriteYes && (len(s.waits) < 2 || s.waits[0] != 2 || s.waits[1] != 4) {
			t.Errorf("%s: waited at %v", c.name, s.waits)
		}
		if len(asked) != 1 || asked[0].Name != "A" || asked[0].NewSize != 5 || !asked[0].Upload {
			t.Errorf("%s: asked %v", c.name, asked)
		}
	}

	// the server cannot replace the file after all
	var asked []OverwriteQuestion
	p, s := connect(echo("A"), M_OASK, M_ERR)
	if ok, err := p.SendFile(path, "A", answering(OverwriteYes, &asked), false, nil, nil); ok || err == nil {
		t.Errorf("got %v %v", ok, err)
	}
	s.check(t, append(append([]any{}, start...), M_OK, M_PEND)...)
}

func TestAskWhenReceiving(t *testing.T) {
	for _, c := range []struct {
		name    string
		answer  OverwriteAnswer
		server  []any
		client  []any
		content string
		err     error
	}{
		{"overwrite", OverwriteYes, []any{uint32(5), []byte("hello"), 0, M_PEND}, []any{M_OK, uint32(5), M_OK, reactionIgnore}, "hello", nil},
		{"skip", OverwriteSkip, []any{statusSkipped, M_PEND}, []any{M_OSKIP, reactionIgnore}, "mine", nil},
		// no M_PEND after quitting
		{"quit", OverwriteQuit, []any{statusQuit}, []any{M_OQUIT, reactionQuit}, "mine", context.Canceled},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "A")
		writeFile(t, path, "mine", time.Unix(5000, 0))
		var asked []OverwriteQuestion
		p, s := connect(append([]any{echo("A"), M_PSTART, offer("A", 5, 1000, 0)}, c.server...)...)
		err := p.ReceiveFile(dir, "A", answering(c.answer, &asked), false, nil, nil)
		if !errors.Is(err, c.err) || (c.err == nil && err != nil) {
			t.Errorf("%s: got %v", c.name, err)
		}
		s.check(t, append([]any{M_GET, "A", echo("A")}, c.client...)...)
		if data, _ := os.ReadFile(path); string(data) != c.content {
			t.Errorf("%s: the file is %q", c.name, data)
		}
		if len(asked) != 1 || asked[0].OldSize != 4 || asked[0].OldTime.Unix() != 5000 || asked[0].NewTime.Unix() != 1000 || asked[0].Upload {
			t.Errorf("%s: asked %v", c.name, asked)
		}
	}
}

// Only the files whose setting is "Ask" are asked about.
func TestAskAccordingToAge(t *testing.T) {
	for _, c := range []struct {
		older, newer byte
		old          int64 // time of the existing file, the offered one has 1000
		want         int
	}{
		{'R', 'A', 999, 0}, {'R', 'A', 1001, 1}, {'R', 'A', 1000, 1},
		{'A', 'R', 999, 1}, {'A', 'R', 1001, 0}, {'S', 'S', 999, 0},
	} {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "A"), "", time.Unix(c.old, 0))
		var asked []OverwriteQuestion
		par := answering(OverwriteSkip, &asked)
		par.OverOlder, par.OverNewer = c.older, c.newer
		p, _ := connect(echo("A"), M_PSTART, offer("A", 0, 1000, 0), 0, M_PEND)
		if err := p.ReceiveFile(dir, "A", par, false, nil, nil); err != nil {
			t.Error(err)
		}
		if len(asked) != c.want {
			t.Errorf("%c/%c, time %d: asked %d times", c.older, c.newer, c.old, len(asked))
		}
	}
}
