package websocket

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/docker/docker/pkg/stdcopy"
)

func TestDemuxLogsTakesTheFramingOff(t *testing.T) {
	var framed bytes.Buffer
	out, errs := stdcopy.NewStdWriter(&framed, stdcopy.Stdout), stdcopy.NewStdWriter(&framed, stdcopy.Stderr)
	// 2,688 is 0x0A80: a newline inside the header.
	long := strings.Repeat("x", 2687) + "\n"
	for _, w := range []struct {
		to   io.Writer
		line string
	}{{out, "first\n"}, {out, "\n"}, {errs, long}, {out, "last\n"}} {
		if _, err := io.WriteString(w.to, w.line); err != nil {
			t.Fatal(err)
		}
	}
	got, err := io.ReadAll(demuxLogs(&framed))
	if err != nil {
		t.Fatal(err)
	}
	if want := "first\n\n" + long + "last\n"; string(got) != want {
		t.Errorf("read %d bytes %.60q, want %d", len(got), got, len(want))
	}
}

func TestValidTextIsWhatATextFrameMayCarry(t *testing.T) {
	if got := validText([]byte("한글 \xc7\xd1 end")); !utf8.Valid(got) || !strings.HasPrefix(string(got), "한글 ") {
		t.Errorf("%q", got)
	}
}
