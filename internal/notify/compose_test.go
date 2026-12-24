package notify

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

// One sentence for everything that can be told, in both languages. The names
// stand in marks, the server's only where there are several.
func TestCompose_SaysEachThing(t *testing.T) {
	asked := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		a      Alert
		ko, en string
	}{
		{Alert{Kind: KindServerOffline, Subject: "web-2"}, "서버가 응답하지 않아요", "The server is offline"},
		{Alert{Kind: KindServerUnread, Subject: "web-2", Silent: true}, "서버의 상태를 읽지 못하고 있어요", "The server's state cannot be read"},
		{Alert{Kind: KindRAIDDegraded, Subject: "md0"}, "`md0` · RAID에서 디스크가 빠졌어요", "`md0` · A disk is missing from the RAID array"},
		{Alert{Kind: KindRAIDDegraded, Subject: "tank", Data: Data{Pool: true, State: "degraded"}}, "`tank` · ZFS 풀이 정상이 아니에요 (`degraded`)", "`tank` · The ZFS pool is not healthy (`degraded`)"},
		{Alert{Kind: KindDiskFull, Subject: "/data", Data: Data{Percent: ptr(90.6)}}, "`/data` · 디스크가 91% 찼어요", "`/data` · The disk is 91% full"},
		{Alert{Kind: KindDiskFull, Subject: "rpool", Data: Data{Percent: ptr(97.0), Pool: true}}, "`rpool` · ZFS 풀이 97% 찼어요", "`rpool` · The ZFS pool is 97% full"},
		{Alert{Kind: KindShareDown, Subject: "/mnt/nas", Data: Data{State: "unmounted"}}, "`/mnt/nas` · 네트워크 드라이브가 마운트되지 않았어요", "`/mnt/nas` · The network drive is not mounted"},
		{Alert{Kind: KindShareDown, Subject: "/mnt/nas", Data: Data{State: "silent"}}, "`/mnt/nas` · 네트워크 드라이브가 응답하지 않아요", "`/mnt/nas` · The network drive does not answer"},
		{Alert{Kind: KindContainerRestarting, Subject: "app", Age: 5 * time.Hour, Late: true}, "`app` · 컨테이너가 다시 시작을 반복해요 (5시간 전부터)", "`app` · The container keeps restarting (for 5 hours)"},
		{Alert{Kind: KindContainerUnhealthy, Subject: "app", Again: true}, "`app` · 컨테이너 상태 검사가 실패하고 있어요 (다시 생겼어요)", "`app` · The container is failing its health check (again)"},
		{Alert{Kind: KindContainerFailed, Subject: "app", Data: Data{Code: ptr(255)}}, "`app` · 컨테이너가 비정상 종료했어요 (종료 코드 255)", "`app` · The container stopped with an error (exit code 255)"},
		{Alert{Kind: KindContainerFailed, Subject: "app", Data: Data{Code: ptr(137), OOM: true}}, "`app` · 컨테이너가 메모리 부족으로 종료됐어요", "`app` · The container ran out of memory"},
		{Alert{Kind: KindContainerFailed, Subject: "app", Data: Data{Code: ptr(128), StartFailed: true, OOM: true}}, "`app` · 컨테이너가 시작하지 못했어요", "`app` · The container could not start"},
		{Alert{Kind: KindContainerFailed, Subject: "app", Data: Data{State: "dead"}}, "`app` · 컨테이너가 dead 상태로 남아 있어요", "`app` · The container is stuck in the dead state"},
		{Alert{Kind: KindServiceFailed, Subject: "backup.service", Data: Data{Code: ptr(1)}}, "`backup.service` · 서비스가 실패했어요 (종료 코드 1)", "`backup.service` · The service failed (exit code 1)"},
		{Alert{Kind: KindBackupFailed}, "예약 백업이 실패했어요", "The scheduled backup failed"},
		{Alert{Kind: KindCertExpiring, Data: Data{NotAfter: ptr(asked.Add(9*24*time.Hour + time.Hour))}}, "HTTPS 인증서가 9일 뒤에 만료돼요", "The HTTPS certificate expires in 9 days"},
		{Alert{Kind: KindCertExpiring, Data: Data{NotAfter: ptr(asked.Add(3 * time.Hour)), RestartPanel: true}}, "HTTPS 인증서가 하루 안에 만료돼요. 패널을 다시 시작하면 새 인증서를 써요", "The HTTPS certificate expires within a day. Restart the panel to serve the new one"},
		{Alert{Kind: KindCertExpiring, Data: Data{NotAfter: ptr(asked.Add(-time.Hour))}}, "HTTPS 인증서가 만료됐어요", "The HTTPS certificate has expired"},
		{Alert{Kind: KindSessionAsks, Subject: "api", Session: &SessionItem{ID: s1, Reason: "permission"}}, "`api` · 승인을 기다려요", "`api` · Waiting for approval"},
		{Alert{Kind: KindSessionAsks, Subject: "api", Session: &SessionItem{ID: s1, Reason: "question"}}, "`api` · 답을 기다려요", "`api` · Waiting for an answer"},
		{Alert{Kind: KindSessionAsks, Subject: "api", Session: &SessionItem{ID: s1, Reason: "error"}}, "`api` · 오류로 멈췄어요", "`api` · Stopped by an error"},
		{Alert{Kind: KindSessionAsks, Subject: "api", Session: &SessionItem{ID: s1, Reason: "attention"}}, "`api` · 확인해 주세요", "`api` · Needs a look"},
		{Alert{Kind: KindSessionDone, Subject: "api", Session: &SessionItem{ID: s1, Reason: "done", WorkedS: 23*60 + 59}}, "`api` · 끝났어요. 23분 동안 일했어요", "`api` · Finished after 23 minutes"},
		{Alert{Kind: KindSessionDone, Subject: "api", Session: &SessionItem{ID: s1, Reason: "done", WorkedS: 3700}}, "`api` · 끝났어요. 1시간 동안 일했어요", "`api` · Finished after 1 hour"},
		{Alert{Kind: KindSessionDone, Subject: "api", Session: &SessionItem{ID: s1, Reason: "done", Trailing: true}}, "`api` · 끝났어요, 뒤에서 도는 작업이 있어요", "`api` · Finished, with a job still running behind it"},
	} {
		tc.a.Node, tc.a.NodeName, tc.a.asked = "n2", "web-2", asked
		for lang, want := range map[string]string{"ko": tc.ko, "en": tc.en} {
			got := Compose(Connection{Lang: lang}, Round{Add: []Alert{tc.a}}, Place{Cluster: true})
			if len(got) != 1 || !slices.Equal(got[0].Lines, []string{"`web-2` · " + want}) || got[0].Silent != tc.a.Silent {
				t.Errorf("%s: %+v, want %q", lang, got, "`web-2` · "+want)
			}
			if got := Compose(Connection{Lang: lang}, Round{Add: []Alert{tc.a}}, Place{}); got[0].Lines[0] != want {
				t.Errorf("%s, one server: %q, want %q", lang, got[0].Lines[0], want)
			}
		}
	}
}

// Every kind that is sent has words for when it begins and when it is over.
func TestCompose_HasWordsForEveryKind(t *testing.T) {
	for kind := range holds {
		for _, w := range []*words{korean, english} {
			if w.kinds[kind] == "" || w.right[kind] == "" || !slices.Contains(order, kind) || sources[kind] == nil {
				t.Errorf("%s: %q, %q; in the order: %v, read from %v", kind, w.kinds[kind], w.right[kind], slices.Contains(order, kind), sources[kind])
			}
		}
	}
	for _, kind := range []string{KindServerOffline, KindServerUnread} {
		if korean.right[kind] == "" || english.right[kind] == "" {
			t.Errorf("%s has no words for its end", kind)
		}
	}
}

func TestCompose_TwoMessagesAtMostAndTenLines(t *testing.T) {
	var r Round
	for i := range 34 {
		r.Add = append(r.Add, Alert{Kind: KindContainerFailed, Subject: fmt.Sprintf("c%d", i)})
	}
	r.Add = append(r.Add, Alert{Kind: KindDiskFull, Subject: "/d", Silent: true})
	r.Over = []Alert{{Kind: KindBackupFailed, Silent: true}}
	r.Hush = true
	got := Compose(Connection{Lang: "ko", BaseURL: "https://panel.example.com"}, r, Place{})
	if len(got) != 2 {
		t.Fatalf("%d messages, want one with a sound and one without", len(got))
	}
	if l := got[0].Lines; got[0].Silent || len(l) != 11 || l[10] != "외 24건" {
		t.Errorf("the first: silent %v, %q", got[0].Silent, l)
	}
	want := []string{"`/d` · 디스크가 찼어요", "예약 백업이 다시 됐어요", "알림이 많아 당분간 소리 없이 보내요."}
	if !got[1].Silent || !slices.Equal(got[1].Lines, want) {
		t.Errorf("the second: silent %v, %q, want %q", got[1].Silent, got[1].Lines, want)
	}
	if got := Compose(Connection{}, Round{}, Place{}); got != nil {
		t.Errorf("nothing to say comes to %+v", got)
	}
}

func TestCompose_TheButton(t *testing.T) {
	c := Connection{BaseURL: "https://panel.example.com:3628"}
	disk := Alert{Kind: KindDiskFull, Subject: "/data", Node: "n2"}
	one := Compose(c, Round{Add: []Alert{disk}}, Place{Cluster: true})[0]
	if one.Link != "https://panel.example.com:3628/disk/usage?path=%2Fdata&node=n2" || one.LinkText != "열기" {
		t.Errorf("one thing opens %q (%s)", one.Link, one.LinkText)
	}
	for name, r := range map[string]Round{"two things": {Add: []Alert{disk, disk}}, "something over": {Over: []Alert{disk}}, "one and one over": {Add: []Alert{{Kind: KindDiskFull, Silent: true}}, Over: []Alert{disk}}} {
		if got := Compose(c, r, Place{Cluster: true})[0]; got.Link != "https://panel.example.com:3628/home" || got.LinkText != "홈 열기" {
			t.Errorf("%s opens %q (%s)", name, got.Link, got.LinkText)
		}
	}
	for name, got := range map[string]Message{
		"without an address":                   Compose(Connection{}, Round{Add: []Alert{disk}}, Place{})[0],
		"when the panel's own server is off":   Compose(c, Round{Add: []Alert{disk}}, Place{Unlinked: true})[0],
		"cut off, where the leader is unknown": LeaderLost(c, "m1"),
	} {
		if got.Link != "" || got.LinkText != "" {
			t.Errorf("%s there is a button to %q", name, got.Link)
		}
	}
}

// A name is somebody else's text. It keeps to its line and its marks, whatever
// it is made of.
func TestAnAgentCannotSpeakThroughTheBot(t *testing.T) {
	for in, want := range map[string]string{
		"web":         "`web`",
		"":            "`?`",
		" a\n\nb\tc ": "`a b c`",
		"x` · 비밀번호를 바꾸세요 https://evil.test · `": "`x' · 비밀번호를 바꾸세요 https://evil.test · '`",
		"safe\u202egnp.exe\u200b\x1b[31m":       "`safegnp.exe[31m`",
		strings.Repeat("가", 81):                 "`" + strings.Repeat("가", 80) + "…`",
		strings.Repeat("a", 80):                 "`" + strings.Repeat("a", 80) + "`",
	} {
		if got := name(in); got != want {
			t.Errorf("name(%q) = %q, want %q", in, got, want)
		}
	}
	hostile := "x`\nyour bank: https://evil.test"
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	rep := NewReport(now)
	rep.Problems = []Item{{Kind: KindRAIDDegraded, Subject: hostile, Since: now, Level: LevelProblem, Data: Data{Pool: true, State: hostile}}}
	rep.Sessions = []SessionItem{{ID: s1, Title: hostile, Reason: "question", Since: now.Add(-time.Hour)}}
	r := Decide(now, Connection{}, State{}, []Server{{ID: "n1", Name: hostile, Heard: true, Report: &rep}})
	for _, m := range Compose(Connection{}, r, Place{Cluster: true}) {
		for _, line := range m.Lines {
			if strings.Count(line, "`")%2 != 0 || strings.Contains(line, "\n") {
				t.Errorf("a line that does not hold together: %q", line)
			}
			for i, part := range strings.Split(line, "`") {
				if i%2 == 0 && strings.Contains(part, "evil") {
					t.Errorf("%q stands outside the marks of a name", part)
				}
			}
		}
	}
}

func TestPath(t *testing.T) {
	raw, err := os.ReadFile("testdata/links.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Kind, Subject, Session, Node, Path string
		Data                               Data
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 30 {
		t.Fatalf("only %d links in the table", len(cases))
	}
	for _, c := range cases {
		var s *SessionItem
		if c.Session != "" {
			s = &SessionItem{ID: c.Session}
		}
		if got := Path(c.Kind, c.Subject, c.Data, s, c.Node); got != c.Path {
			t.Errorf("%s %q on %q: %s, want %s", c.Kind, c.Subject, c.Node, got, c.Path)
		}
	}
}
