package attention

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"

	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/feature/disk"
	"github.com/svrforum/SFPanel/internal/feature/packages"
	"github.com/svrforum/SFPanel/internal/feature/services"
	"github.com/svrforum/SFPanel/internal/monitor"
	"github.com/svrforum/SFPanel/internal/notify"
)

var noon = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

// server is an evaluator on a clock that the test turns, with one source that
// says whatever the test wants.
type server struct {
	*Evaluator
	t    *testing.T
	now  time.Time
	says []found
	err  error
}

func newDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if err := sfdb.RunMigrations(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func newServer(t *testing.T) *server {
	s := &server{t: t, now: noon}
	s.Evaluator = &Evaluator{DB: newDB(t), Now: func() time.Time { return s.now }}
	s.Probes = []probe{{source: "it", owns: func(string, string) bool { return true }, read: func(context.Context) ([]found, error) { return s.says, s.err }}}
	return s
}

// after is the answer d later, never one from the cache.
func (s *server) after(d time.Duration, says ...found) notify.Report {
	s.t.Helper()
	s.now, s.says = s.now.Add(d), says
	return s.Report(context.Background())
}

func (s *server) dismiss(id string, always bool) notify.Report {
	s.t.Helper()
	r, err := s.Dismiss(context.Background(), id, always)
	if err != nil {
		s.t.Fatalf("dismiss %s: %v", id, err)
	}
	return r
}

func one(t *testing.T, list []notify.Item) notify.Item {
	t.Helper()
	if len(list) != 1 {
		t.Fatalf("want one item, got %+v", list)
	}
	return list[0]
}

func diskAt(percent float64) found { return full("/", percent, false)[1] }

func failed(at time.Time) found {
	return found{kind: notify.KindContainerFailed, subject: "web", at: at}
}

func TestAnItemKeepsTheMomentItBegan(t *testing.T) {
	s := newServer(t)
	first := one(t, s.after(0, found{kind: notify.KindContainerRestarting, subject: "web", at: noon.Add(-time.Hour)}).Problems)
	if !first.Since.Equal(noon.Add(-time.Hour)) {
		t.Fatalf("since %v is not when it began", first.Since)
	}
	for i := range 10 { // the crashes it is counted from fall off the record one by one
		got := one(t, s.after(time.Minute, found{kind: notify.KindContainerRestarting, subject: "web", at: noon.Add(time.Duration(i) * time.Minute)}).Problems)
		if got.ID != first.ID || !got.Since.Equal(first.Since) {
			t.Fatalf("look %d: %+v, began as %+v", i, got, first)
		}
	}
	if r := s.after(time.Minute); len(r.Problems) != 0 {
		t.Fatalf("over, and still there: %+v", r.Problems)
	}
}

func TestASourceThatFailsKeepsWhatItSaid(t *testing.T) {
	s := newServer(t)
	first := one(t, s.after(0, failed(noon.Add(-time.Hour))).Problems)
	s.err = errors.New("no answer")
	r := s.after(time.Minute)
	if got := one(t, r.Problems); got.ID != first.ID || !slices.Contains(r.Unread, "it") {
		t.Fatalf("kept %+v, unread %v", got, r.Unread)
	}
	s.err = nil
	if r := s.after(time.Minute); len(r.Problems) != 0 || len(r.Unread) != 0 {
		t.Fatalf("read again and gone, got %+v, unread %v", r.Problems, r.Unread)
	}
}

func TestPutAsideUntilItHappensAgain(t *testing.T) {
	s := newServer(t)
	first := one(t, s.after(0, failed(noon.Add(-time.Hour))).Problems)
	if r := s.dismiss(first.ID, false); len(r.Problems) != 0 || one(t, r.Dismissed).ID != first.ID {
		t.Fatalf("not put aside: %+v", r)
	}
	if !PutAside(context.Background(), s.DB)["web"] {
		t.Error("the container pages do not know that it was put aside")
	}
	if r := s.after(time.Hour, failed(noon.Add(-time.Hour))); len(r.Problems) != 0 {
		t.Fatalf("came back by itself: %+v", r.Problems)
	}
	if _, err := s.Dismiss(context.Background(), first.ID, false); !errors.Is(err, ErrItemGone) {
		t.Errorf("dismissing it twice: %v", err)
	}
	again := one(t, s.after(time.Minute, failed(noon.Add(30*time.Minute))).Problems)
	if again.ID == first.ID {
		t.Error("a later end has the id of the first")
	}
	r := s.dismiss(again.ID, false)
	r, err := s.Restore(context.Background(), one(t, r.Dismissed).ID)
	if err != nil || one(t, r.Problems).ID != again.ID {
		t.Fatalf("restored: %+v, %v", r, err)
	}
	// It was put aside for how it ended, and now cannot be started at all.
	s.dismiss(again.ID, false)
	r = s.after(time.Minute, found{kind: notify.KindContainerFailed, subject: "web", data: notify.Data{StartFailed: true}})
	noStart := one(t, r.Problems)
	s.dismiss(noStart.ID, false)
	if r = s.after(time.Hour, found{kind: notify.KindContainerFailed, subject: "web", data: notify.Data{StartFailed: true}}); one(t, r.Dismissed).ID != noStart.ID {
		t.Fatalf("a failed start without a time is new at every look: %+v", r)
	}
}

func TestAServicesTimeMayShiftByASecond(t *testing.T) {
	s := newServer(t)
	unit := func(at time.Time) found {
		return found{kind: notify.KindServiceFailed, subject: "x.service", at: at}
	}
	first := one(t, s.after(0, unit(noon.Add(-time.Hour))).Problems)
	s.dismiss(first.ID, false)
	if r := s.after(time.Minute, unit(noon.Add(-time.Hour+time.Second))); len(r.Problems) != 0 {
		t.Fatalf("the same failure, a second off, is new: %+v", r.Problems)
	}
	if r := s.after(time.Minute, unit(noon.Add(time.Minute))); len(r.Problems) != 1 {
		t.Fatalf("a new failure is not told of: %+v", r)
	}
}

func TestADisksRow(t *testing.T) {
	type step struct {
		percent float64
		dismiss bool
		want    string // "", "notice", "problem", "aside"; "new " before it for a new item
	}
	for name, steps := range map[string][]step{
		"goes up and down around 85":  {{84, false, ""}, {86, true, "new notice"}, {84, false, ""}, {86, false, "aside"}},
		"was well below":              {{86, true, "new notice"}, {79, false, ""}, {86, false, "new notice"}},
		"put aside, then a problem":   {{86, true, "new notice"}, {89, false, "aside"}, {91, false, "new problem"}},
		"put aside, five points more": {{91, true, "new problem"}, {95, false, "aside"}, {96, false, "new problem"}},
		"put aside, then full":        {{96, true, "new problem"}, {98, false, "aside"}, {99, false, "new problem"}},
		"one problem around 90":       {{91, false, "new problem"}, {89, false, "problem"}, {91, false, "problem"}},
		"two problems":                {{91, false, "new problem"}, {84, false, ""}, {91, false, "new problem"}},
		"the edges":                   {{84.9, false, ""}, {85, false, "new notice"}, {90, false, "new problem"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			last := ""
			for i, st := range steps {
				r := s.after(time.Hour, diskAt(st.percent))
				got, id := "", last
				switch {
				case len(r.Problems) == 1:
					got, id = r.Problems[0].Level, r.Problems[0].ID
				case len(r.Dismissed) == 1:
					got, id = "aside", r.Dismissed[0].ID
				}
				if id != last {
					got = "new " + got
				}
				if last = id; got != st.want {
					t.Fatalf("step %d at %v %%: %q, want %q", i, st.percent, got, st.want)
				}
				if st.dismiss {
					s.dismiss(id, false)
				}
			}
		})
	}
	s := newServer(t)
	s.after(0, diskAt(86))
	got := one(t, s.after(10*24*time.Hour, diskAt(91)).Problems)
	if !got.Since.Equal(s.now) || got.Stale {
		t.Errorf("ten days at 86 and then 91: since %v, stale %v; it became a problem now", got.Since, got.Stale)
	}
}

func TestStaleIsHowOldItWasWhenFirstSeen(t *testing.T) {
	s := newServer(t)
	for i := range 10 {
		if !one(t, s.after(time.Hour, failed(noon.Add(-72*time.Hour))).Problems).Stale {
			t.Fatalf("look %d: three days old before anybody looked, and news", i)
		}
	}
	e := &Evaluator{DB: s.DB, Probes: s.Probes, Now: s.Now} // the panel starts again
	if !one(t, e.Report(context.Background()).Problems).Stale {
		t.Error("news after a restart of the panel")
	}
	s = newServer(t)
	at := noon.Add(-time.Hour)
	s.after(0, failed(at))
	if one(t, s.after(48*time.Hour, failed(at)).Problems).Stale {
		t.Error("seen an hour after it began, and called stale two days later")
	}
}

func TestHiddenForGood(t *testing.T) {
	s := newServer(t)
	r := s.dismiss(one(t, s.after(0, failed(noon)).Problems).ID, true)
	want := notify.MutedItem{Kind: notify.KindContainerFailed, Subject: "web"}
	for _, step := range []string{"now", "gone", "back"} {
		if len(r.Problems)+len(r.Dismissed) != 0 || !slices.Contains(r.Muted, want) {
			t.Fatalf("%s: %+v", step, r)
		}
		says := []found{failed(noon.Add(time.Hour))}
		if step == "now" {
			says = nil
		}
		r = s.after(time.Hour, says...)
	}
	r, err := s.RestoreMuted(context.Background(), want.Kind, want.Subject)
	if err != nil || len(r.Problems) != 1 || len(r.Muted) != 0 {
		t.Fatalf("restored: %+v, %v", r, err)
	}
	if _, err := s.RestoreMuted(context.Background(), want.Kind, want.Subject); !errors.Is(err, ErrItemGone) {
		t.Errorf("restoring it twice: %v", err)
	}
}

func TestOneAnswerForAllWhoAsk(t *testing.T) {
	looks, hold := 0, make(chan struct{})
	e := &Evaluator{DB: newDB(t), Now: func() time.Time { return noon }}
	e.Probes = []probe{{source: "it", owns: kinds(), read: func(context.Context) ([]found, error) {
		looks++
		<-hold
		return []found{failed(noon)}, nil
	}}}
	left, leave := context.WithCancel(context.Background())
	gone := make(chan notify.Report)
	go func() { gone <- e.Report(left) }()
	leave()
	if r := <-gone; !slices.Contains(r.Unread, "it") {
		t.Errorf("one that left was told that all is well: %+v", r)
	}
	close(hold)
	if r := e.Report(context.Background()); len(r.Problems) != 1 || looks != 1 {
		t.Errorf("%d looks, answer %+v; want the one look the first reader began", looks, r)
	}
}

func TestASourceThatHangsCostsOnlyItself(t *testing.T) {
	s := newServer(t)
	hold := make(chan struct{})
	defer close(hold)
	s.Probes = append(s.Probes, probe{source: "stuck", owns: kinds("x"), read: func(context.Context) ([]found, error) { <-hold; return nil, nil }})
	began := time.Now()
	r := s.after(0, failed(noon))
	if took := time.Since(began); took > budget+2*time.Second {
		t.Errorf("took %v", took)
	}
	if len(r.Problems) != 1 || !slices.Equal(r.Unread, []string{"stuck"}) {
		t.Errorf("problems %+v, unread %v", r.Problems, r.Unread)
	}
}

type dockerStub struct {
	list    []container.Summary
	inspect map[string]container.InspectResponse
	err     error // of every inspect
}

func (d *dockerStub) ListContainers(context.Context) ([]container.Summary, error) { return d.list, nil }
func (d *dockerStub) GetContainer(_ context.Context, id string) (container.InspectResponse, error) {
	return d.inspect[id], d.err
}

const canary = "CANARY-/srv/secret"

// A server with everything wrong with it: every kind arrives with what the
// pages and the messages need, and none of the text that came along.
func TestEverySource(t *testing.T) {
	db := newDB(t)
	if _, err := db.Exec(`INSERT INTO backup_schedule (id, enabled, last_status, last_error) VALUES (1, 1, 'error', ?)
		ON CONFLICT (id) DO UPDATE SET enabled = 1, last_status = 'error', last_error = excluded.last_error`, canary); err != nil {
		t.Fatal(err)
	}
	d := &dockerStub{
		list: []container.Summary{{ID: "c1", Names: []string{"/web"}, State: "created", Status: "Created", Labels: map[string]string{"com.docker.compose.project": "shop"}}},
		inspect: map[string]container.InspectResponse{"c1": {ContainerJSONBase: &container.ContainerJSONBase{ID: "c1", State: &container.State{
			Status: "created", ExitCode: 128, Error: canary}}}},
	}
	until := noon.Add(3 * 24 * time.Hour)
	src := Sources{
		DB: db, Now: func() time.Time { return noon },
		Docker: func() monitor.ContainerStateClient { return d },
		Services: func(context.Context) ([]services.Failed, error) {
			return []services.Failed{{Unit: "x.service", Code: 137, Since: noon.Add(-time.Hour)}}, nil
		},
		Filesystems: func(context.Context) ([]disk.Filesystem, error) {
			return []disk.Filesystem{{MountPoint: "/", UsePercent: 40}, {MountPoint: "/srv", UsePercent: 92}}, nil
		},
		Pools: func(context.Context) ([]disk.Pool, error) {
			return []disk.Pool{{Name: "rpool", Capacity: 97, Health: "ONLINE"}, {Name: "tank", Capacity: 40, Health: "DEGRADED"}}, nil
		},
		Shares:        func(context.Context) ([]disk.ShareState, error) { return []disk.ShareState{{Mount: "/mnt/nas", State: "silent"}}, nil },
		Arrays:        func() ([]string, error) { return []string{"md0"}, nil },
		Backup:        func() (bool, bool, error) { return true, true, nil },
		Certificate:   func(context.Context) (time.Time, bool, bool, error) { return until, true, true, nil },
		Updates:       func() (packages.Pending, bool) { return packages.Pending{Total: 55, Security: 3}, true },
		FirewallOff:   func() bool { return true },
		Without2FA:    func() (int, error) { return 1, nil },
		Connected:     func() bool { return false },
		AlertsFailing: func() (time.Time, bool) { return noon.Add(-2 * time.Hour), true },
	}
	rebootFile = filepath.Join(t.TempDir(), "none")
	t.Cleanup(func() { rebootFile = "/var/run/reboot-required" })
	clock := noon
	e := &Evaluator{DB: db, Probes: src.Probes(), Now: func() time.Time { return clock }}
	r := e.Report(context.Background())

	var got []string
	for _, i := range slices.Concat(r.Problems, r.Suggestions) {
		got = append(got, i.Kind+" "+i.Subject)
	}
	slices.Sort(got)
	want := []string{"alerts_failing ", "backup_failed ", "cert_expiring ", "container_failed web", "disk_full /srv", "disk_full rpool",
		"firewall_off ", "no_2fa ", "no_alerts ", "raid_degraded md0", "raid_degraded tank", "service_failed x.service", "share_down /mnt/nas", "updates "}
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if len(r.Unread) != 0 {
		t.Errorf("unread %v", r.Unread)
	}
	if r.Disk == nil || r.Disk.Mount != "rpool" || r.Disk.Percent != 97 {
		t.Errorf("fullest %+v", r.Disk)
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "CANARY") {
		t.Errorf("the answer carries text that somebody else wrote: %s", raw)
	}

	// Docker does not describe the container in time: it is not over.
	at := slices.IndexFunc(r.Problems, func(i notify.Item) bool { return i.Kind == notify.KindContainerFailed })
	if got := r.Problems[at].Data.Stack; got != "shop" {
		t.Errorf("the container's stack is %q", got)
	}
	id := r.Problems[at].ID
	if _, err := e.Dismiss(context.Background(), id, false); err != nil {
		t.Fatal(err)
	}
	for _, d.err = range []error{context.DeadlineExceeded, nil} {
		clock = clock.Add(time.Minute)
		r = e.Report(context.Background())
		if one(t, r.Dismissed).ID != id {
			t.Fatalf("inspect %v: put aside was %+v", d.err, r.Dismissed)
		}
	}

	// An agent has neither accounts nor alerts, and one that has not counted its
	// updates yet does not say that there are none.
	src.Without2FA, src.Connected, src.AlertsFailing, src.Docker = nil, nil, nil, nil
	src.Updates = func() (packages.Pending, bool) { return packages.Pending{}, false }
	r = (&Evaluator{DB: newDB(t), Probes: src.Probes(), Now: e.Now}).Report(context.Background())
	for _, i := range slices.Concat(r.Problems, r.Suggestions) {
		if slices.Contains([]string{notify.KindNo2FA, notify.KindNoAlerts, notify.KindAlertsFailing, notify.KindUpdates}, i.Kind) {
			t.Errorf("an agent said %s", i.Kind)
		}
	}
	if !slices.Equal(r.Unread, []string{notify.SourceUpdates}) {
		t.Errorf("unread %v", r.Unread)
	}
}

// The panel starts again, and its first look cannot reach the source.
func TestARestartDoesNotForgetWhatWasPutAside(t *testing.T) {
	s := newServer(t)
	id := one(t, s.after(0, failed(noon.Add(-time.Hour))).Problems).ID
	s.dismiss(id, false)
	s.Evaluator = &Evaluator{DB: s.DB, Probes: s.Probes, Now: s.Now}
	s.err = errors.New("no answer")
	s.after(time.Minute)
	s.err = nil
	if r := s.after(time.Minute, failed(noon.Add(-time.Hour))); len(r.Problems) != 0 || one(t, r.Dismissed).ID != id {
		t.Errorf("it came back: %+v", r)
	}
}
