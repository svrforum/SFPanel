package cron

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

// TestCreateJob_GracefulWhenCrontabMissing is the regression test for Task
// 3.3: on a node without crontab installed, the mutating endpoints must
// return 503 with an explanatory message rather than wrapping the
// exec.LookPath failure into a generic 500. The MockCommander's Exists
// returns false for unseeded binaries, simulating the missing-binary case.
func TestCreateJob_GracefulWhenCrontabMissing(t *testing.T) {
	h := &Handler{Cmd: exec.NewMockCommander()}
	body := `{"schedule":"@daily","command":"/usr/bin/true"}`
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/cron/jobs", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	_ = h.CreateJob(c)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status=%d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), response.ErrCronError) {
		t.Errorf("response did not signal ErrCronError: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "not installed") {
		t.Errorf("response did not explain the missing-binary cause: %s", rec.Body.String())
	}
}

// TestUpdateJob_GracefulWhenCrontabMissing — UpdateJob requires a valid id
// param and a non-empty body, both of which must pass before the guard
// fires. Schedule "@daily" + command "/usr/bin/true" reach the Exists
// check at the top of the handler.
func TestUpdateJob_GracefulWhenCrontabMissing(t *testing.T) {
	h := &Handler{Cmd: exec.NewMockCommander()}
	body := `{"schedule":"@daily","command":"/usr/bin/true"}`
	e := echo.New()
	req := httptest.NewRequest(http.MethodPut, "/cron/jobs/0", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues("0")

	_ = h.UpdateJob(c)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status=%d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), response.ErrCronError) {
		t.Errorf("response did not signal ErrCronError: %s", rec.Body.String())
	}
}

// TestDeleteJob_GracefulWhenCrontabMissing — DeleteJob takes no body, just
// the id param. The guard must trip before readCrontab is even called.
func TestDeleteJob_GracefulWhenCrontabMissing(t *testing.T) {
	h := &Handler{Cmd: exec.NewMockCommander()}
	e := echo.New()
	req := httptest.NewRequest(http.MethodDelete, "/cron/jobs/0", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues("0")

	_ = h.DeleteJob(c)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status=%d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), response.ErrCronError) {
		t.Errorf("response did not signal ErrCronError: %s", rec.Body.String())
	}
}

func TestParseCronLine_StandardJob(t *testing.T) {
	job := parseCronLine("0 3 * * * /usr/bin/backup.sh", 0)
	if job.Type != "job" {
		t.Errorf("Type: got %q, want job", job.Type)
	}
	if job.Schedule != "0 3 * * *" {
		t.Errorf("Schedule: got %q, want '0 3 * * *'", job.Schedule)
	}
	if job.Command != "/usr/bin/backup.sh" {
		t.Errorf("Command: got %q, want /usr/bin/backup.sh", job.Command)
	}
	if !job.Enabled {
		t.Error("Enabled: expected true for un-commented job")
	}
}

func TestParseCronLine_PredefinedSchedule(t *testing.T) {
	job := parseCronLine("@daily /usr/bin/cleanup.sh", 1)
	if job.Type != "job" {
		t.Errorf("Type: got %q", job.Type)
	}
	if job.Schedule != "@daily" {
		t.Errorf("Schedule: got %q, want @daily", job.Schedule)
	}
	if job.Command != "/usr/bin/cleanup.sh" {
		t.Errorf("Command: got %q", job.Command)
	}
}

func TestParseCronLine_DisabledJob(t *testing.T) {
	job := parseCronLine("# 0 3 * * * /usr/bin/backup.sh", 2)
	if job.Type != "job" {
		t.Errorf("Type: got %q, want job (disabled)", job.Type)
	}
	if job.Enabled {
		t.Error("Enabled: expected false for commented-out job")
	}
	if job.Schedule != "0 3 * * *" {
		t.Errorf("Schedule: got %q", job.Schedule)
	}
}

func TestParseCronLine_PlainComment(t *testing.T) {
	job := parseCronLine("# this is just a comment", 3)
	if job.Type != "comment" {
		t.Errorf("Type: got %q, want comment", job.Type)
	}
	if job.Enabled {
		t.Error("Enabled: comment should not be Enabled")
	}
}

func TestParseCronLine_EnvAssignment(t *testing.T) {
	job := parseCronLine("PATH=/usr/local/bin:/usr/bin", 4)
	if job.Type != "env" {
		t.Errorf("Type: got %q, want env", job.Type)
	}
	if job.Command != "PATH=/usr/local/bin:/usr/bin" {
		t.Errorf("Command: got %q", job.Command)
	}
}

func TestParseCronLine_Empty(t *testing.T) {
	job := parseCronLine("   ", 5)
	if job.Type != "comment" {
		t.Errorf("Type: got %q, want comment", job.Type)
	}
}

func TestExtractScheduleAndCommand(t *testing.T) {
	cases := []struct {
		line, schedule, command string
	}{
		{"0 3 * * * /usr/bin/backup", "0 3 * * *", "/usr/bin/backup"},
		{"*/5 * * * * /opt/job", "*/5 * * * *", "/opt/job"},
		{"@reboot /etc/init.sh", "@reboot", "/etc/init.sh"},
		{"@daily echo hi", "@daily", "echo hi"},
		// less than 6 fields → schedule empty, line preserved as command
		// for the caller to inspect (current behavior).
		{"echo hi", "", "echo hi"},
		// pipes / args inside command preserved
		{"0 3 * * * /usr/bin/backup --rsync /src /dst", "0 3 * * *", "/usr/bin/backup --rsync /src /dst"},
	}
	for _, c := range cases {
		schedule, command := extractScheduleAndCommand(c.line)
		if schedule != c.schedule || command != c.command {
			t.Errorf("extractScheduleAndCommand(%q) = (%q,%q); want (%q,%q)",
				c.line, schedule, command, c.schedule, c.command)
		}
	}
}

func TestIsCronField(t *testing.T) {
	// Regex is `^[0-9*,/\-?LW#]+$` — strictly numeric/operators. The month and
	// weekday names are isScheduleField's, which knows which field it reads.
	cases := []struct {
		field string
		ok    bool
	}{
		{"*", true},
		{"0", true}, {"59", true}, {"23", true},
		{"*/5", true}, {"5,10,15", true}, {"1-5", true},
		{"L", true}, {"W", true}, {"#", true}, // crontab special chars
		{"", false},
		{"sun", false}, {"mon-fri", false}, {"abc", false},
		// Trailing comma is currently accepted because the regex matches
		// the character class, not the structure. Documented here as the
		// observed behavior — not a security issue (writeCrontab calls
		// isValidSchedule which exercises the full 5-field check).
		{"1,", true},
	}
	for _, c := range cases {
		got := isCronField(c.field)
		if got != c.ok {
			t.Errorf("isCronField(%q) = %v; want %v", c.field, got, c.ok)
		}
	}
}

func TestIsValidSchedule(t *testing.T) {
	cases := []struct {
		schedule string
		want     bool
	}{
		// Predefined keywords
		{"@reboot", true},
		{"@hourly", true},
		{"@daily", true},
		{"@weekly", true},
		{"@monthly", true},
		{"@yearly", true},
		{"@annually", true},
		{"@midnight", true},
		// Case-insensitivity on predefined keywords
		{"@Daily", true},
		{"@MIDNIGHT", true},
		// Unknown predefined keyword
		{"@bogus", false},
		// 5-field schedules
		{"* * * * *", true},
		{"0 9 * * 1-5", true},
		{"0 9 * * MON-FRI", true},
		{"30 4 1 jan,jul *", true},
		{"0 9 * * monday", false},
		{"mon 9 * * *", false},
		{"*/5 * * * *", true},
		{"15,45 8-17 * * *", true},
		// Wrong number of fields
		{"* * * *", false},
		{"* * * * * *", false},
		// Empty / whitespace
		{"", false},
		{"   ", false},
		// Embedded newline rejection — a schedule containing \n could
		// inject a fresh crontab entry when writeCrontab pipes the
		// composed text back to `crontab -`. isCronField already rejects
		// non-numeric content per-field, but defense-in-depth check at
		// the top-level matters because writeCrontab trusts the validated
		// string.
		{"* * * * *\nrm -rf /", false},
		// Shell metacharacters in a field
		{"* * * * `id`", false},
	}
	for _, c := range cases {
		got := isValidSchedule(c.schedule)
		if got != c.want {
			t.Errorf("isValidSchedule(%q) = %v; want %v", c.schedule, got, c.want)
		}
	}
}

// A weekday written by name is a job like any other: it was listed as a
// comment, which the page hides.
func TestParseCronLine_NamedFields(t *testing.T) {
	job := parseCronLine("0 9 * * MON-FRI /usr/local/bin/report", 0)
	if job.Type != "job" || job.Schedule != "0 9 * * MON-FRI" || !job.Enabled {
		t.Errorf("parsed as %+v", job)
	}
	if c := parseCronLine("# see the notes for mar and sun below", 0); c.Type != "comment" {
		t.Errorf("a comment was read as %+v", c)
	}
}

func runJob(t *testing.T, crontab, target string) (*httptest.ResponseRecorder, *exec.MockCommander) {
	t.Helper()
	cmd := exec.NewMockCommander()
	cmd.SetOutput("exists:crontab", "", nil)
	cmd.SetOutput("crontab", crontab, nil)
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, target, nil), rec)
	c.SetParamNames("id")
	c.SetParamValues("2")
	if err := (&Handler{Cmd: cmd}).RunJob(c); err != nil {
		t.Fatal(err)
	}
	return rec, cmd
}

func TestRunJob_RunsInTheCrontabsShellAndChecksTheLine(t *testing.T) {
	const crontab = "SHELL=/bin/bash\nTARGET=\"a b\"\n0 1 * * * [[ -n $TARGET ]]\nLATER=1\n"

	rec, cmd := runJob(t, crontab, "/cron/2/run?expected_raw="+url.QueryEscape("0 1 * * * [[ -n $TARGET ]]"))
	if rec.Code != http.StatusOK {
		t.Fatalf("answered %d: %s", rec.Code, rec.Body)
	}
	last := cmd.Calls[len(cmd.Calls)-1]
	if last.Name != "/bin/bash" {
		t.Errorf("ran in %q, want the crontab's /bin/bash", last.Name)
	}
	shell, env := crontabEnv([]string{"SHELL=/bin/bash", `TARGET="a b"`})
	if shell != "/bin/bash" || len(env) != 2 || env[1] != "TARGET=a b" {
		t.Errorf("shell %q, env %q", shell, env)
	}

	rec, cmd = runJob(t, crontab, "/cron/2/run?expected_raw="+url.QueryEscape("0 1 * * * something else"))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), response.ErrCronConflict) {
		t.Errorf("a line that moved answered %d: %s", rec.Code, rec.Body)
	}
	if last := cmd.Calls[len(cmd.Calls)-1]; last.Name != "crontab" {
		t.Errorf("a line that moved was run all the same: %+v", last)
	}
}
