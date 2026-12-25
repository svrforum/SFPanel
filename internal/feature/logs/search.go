package logs

import (
	"context"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

const maxQueryRunes = 200

// lineQuery is what a reader looks for in a log.
type lineQuery struct {
	// Text is looked for as it stands, case ignored.
	Text string
	// Errors keeps the lines that report one.
	Errors bool
}

func (q lineQuery) asked() bool { return q.Text != "" || q.Errors }

func (q lineQuery) matcher() func(string) bool {
	text := strings.ToLower(q.Text)
	return func(line string) bool {
		return (text == "" || strings.Contains(strings.ToLower(line), text)) && (!q.Errors || isErrorLine(line))
	}
}

// errorWord and noError are the page's own rule for a line it colours red
// (web/src/components/logviewer/logViewUtils.tsx); testdata/error_lines.json
// holds both to it.
var (
	errorWord = regexp.MustCompile(`(?i)\b(error|failed|failure|fatal|panic|critical|emerg|segfault|out of memory)\b`)
	noError   = regexp.MustCompile(`"error":(""|null)`)
)

func isErrorLine(line string) bool {
	return errorWord.MatchString(noError.ReplaceAllString(line, ""))
}

// searchLog goes through a whole log, and the file rotated away before it
// unless that is compressed, and returns the last n lines asked for with how
// many there are. Memory is bounded by n, not by the log.
func searchLog(ctx context.Context, info logSourceInfo, n int, q lineQuery) ([]string, int, error) {
	tail, keep := newLineTail(n), q.matcher()
	for _, path := range []string{info.Path + ".1", info.Path} {
		if err := readLines(ctx, info.Filter, path, func(r io.Reader) { tail.read(r, keep) }); err != nil && !os.IsNotExist(err) {
			return nil, 0, err
		}
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
	}
	return tail.lines(), tail.total, nil
}

// readLines hands over a file, or the lines of it a source is made of.
func readLines(ctx context.Context, filter, path string, take func(io.Reader)) error {
	f, err := os.Open(path) // #nosec G304 — a path of the source table, as ReadLog reads it.
	if err != nil {
		return err
	}
	defer f.Close()
	if filter == "" {
		take(contextReader{ctx, f})
		return nil
	}
	// Streamed out of grep as filteredTail does: Commander holds all it prints.
	// #nosec G204 — the filter is the hardcoded table's.
	cmd := exec.CommandContext(ctx, "grep", "-E", filter)
	cmd.Stdin = f
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	take(out)
	_ = cmd.Wait() // grep exits 1 on no matches — that is fine
	return nil
}

// contextReader ends a read of a large file with the request that asked for it.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
