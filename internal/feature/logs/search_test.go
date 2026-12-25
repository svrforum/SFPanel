package logs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The page colours a line by the same rule; its test reads the same file.
func TestIsErrorLine(t *testing.T) {
	raw, err := os.ReadFile("testdata/error_lines.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Line  string `json:"line"`
		Error bool   `json:"error"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("cases: %v, %d", err, len(cases))
	}
	for _, c := range cases {
		if got := isErrorLine(c.Line); got != c.Error {
			t.Errorf("isErrorLine(%q) = %v, want %v", c.Line, got, c.Error)
		}
	}
}

// fileHost is a Handler whose system and firewall logs are the given files.
func fileHost(t *testing.T, now, before string) *Handler {
	t.Helper()
	h, _ := journalHost(t, "", nil)
	path := filepath.Join(t.TempDir(), "syslog")
	for p, text := range map[string]string{path: now, path + ".1": before} {
		if text == "" {
			continue
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"syslog", "firewall"} {
		info := h.builtinSources()[id]
		info.Path = path
		h.builtinSources()[id] = info
	}
	return h
}

// The page searched the lines it had loaded, 5,000 at most, and called a
// match further back "no results".
func TestReadLogSearchesTheWholeLog(t *testing.T) {
	var now strings.Builder
	now.WriteString("the backup Failed at three\n")
	for i := range 6000 {
		fmt.Fprintf(&now, "ordinary line %d\n", i)
	}
	h := fileHost(t, now.String(), "yesterday: BACKUP failed\nyesterday: fine\n")

	for _, c := range []struct {
		query string
		want  []string
		total int
	}{
		{"q=backup+failed&lines=100", []string{"yesterday: BACKUP failed", "the backup Failed at three"}, 2},
		{"errors=1&lines=100", []string{"yesterday: BACKUP failed", "the backup Failed at three"}, 2},
		{"errors=1&q=yesterday&lines=100", []string{"yesterday: BACKUP failed"}, 1},
		{"q=ordinary&lines=2", []string{"ordinary line 5998", "ordinary line 5999"}, 6000},
		// The text is looked for as it stands, not as a pattern.
		{"q=" + url.QueryEscape("line .*") + "&lines=5", []string{}, 0},
	} {
		status, got, body := readLog(t, h, "source=syslog&"+c.query)
		if status != http.StatusOK || !got.Searched || got.TotalLines != c.total || !reflect.DeepEqual(got.Lines, c.want) {
			t.Errorf("%s: status %d, searched %v, total %d, lines %q; want total %d, %q — %.200s", c.query, status, got.Searched, got.TotalLines, got.Lines, c.total, c.want, body)
		}
	}
	if _, got, _ := readLog(t, h, "source=syslog&lines=3"); got.Searched || len(got.Lines) != 3 {
		t.Errorf("a plain read: searched %v, %d lines", got.Searched, len(got.Lines))
	}
}

// A source made of some of a file's lines is searched among those alone.
func TestReadLogSearchKeepsToTheSourcesOwnLines(t *testing.T) {
	if _, err := exec.LookPath("grep"); err != nil {
		t.Skip("no grep")
	}
	h := fileHost(t, "[UFW BLOCK] SRC=192.0.2.7\nsshd: 192.0.2.7 failed\n[UFW BLOCK] SRC=192.0.2.8\n", "")
	_, got, body := readLog(t, h, "source=firewall&q=192.0.2.7")
	if want := []string{"[UFW BLOCK] SRC=192.0.2.7"}; !reflect.DeepEqual(got.Lines, want) {
		t.Fatalf("lines %q, want %q — %s", got.Lines, want, body)
	}
}

func TestReadLogRefusesAVeryLongSearch(t *testing.T) {
	h := fileHost(t, "x\n", "")
	status, _, body := readLog(t, h, "source=syslog&q="+strings.Repeat("a", maxQueryRunes+1))
	if status != http.StatusBadRequest || !strings.Contains(body, "characters at most") {
		t.Fatalf("status %d, %s", status, body)
	}
}

func TestJournalSearch(t *testing.T) {
	h, m := journalHost(t, "", nil)
	for _, q := range []string{"source=syslog&lines=50&q=a.b", "source=syslog&lines=50&errors=1", "source=firewall&lines=50&q=x"} {
		if status, got, body := readLog(t, h, q); status != http.StatusOK || !got.Searched {
			t.Fatalf("%s: status %d, %s", q, status, body)
		}
	}
	calls := journalCalls(m)
	tails := [][]string{
		{"--case-sensitive=no", "--grep", `a\.b`},
		{"-p", "err"},
		{"--case-sensitive=no", "--grep", "(?=.*(UFW|DOCKER-USER))(?=.*x)"},
	}
	if len(calls) != len(tails) {
		t.Fatalf("calls %q", calls)
	}
	for i, want := range tails {
		if got := calls[i][len(calls[i])-len(want):]; !reflect.DeepEqual(got, want) {
			t.Errorf("call %d ends in %q, want %q", i, got, want)
		}
	}
}
