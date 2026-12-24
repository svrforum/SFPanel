package notify

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
)

// Message is one alert message.
type Message struct {
	// Lines are plain text; each is shown as one line whatever is in it. What
	// stands between two ` is a name: it is set as code, in which an address
	// is no link. Whoever writes a line takes the ` out of the name (clean).
	Lines []string
	// Link is the page the message opens, and LinkText the button's word.
	Link     string
	LinkText string
	Silent   bool
}

// Place is what the lines and the links depend on beside the alerts.
type Place struct {
	Cluster bool // the servers are named
	// Unlinked: the panel's address is the server that is off, so that no link
	// leads anywhere.
	Unlinked bool
}

// maxLines is how many things a message names; the others are counted.
const maxLines = 10

// Compose puts a round into words: at most two messages, one with a sound and
// one without.
func Compose(c Connection, r Round, p Place) []Message {
	w := korean
	if c.Lang == "en" {
		w = english
	}
	var loud, silent []Alert
	for _, a := range r.Add {
		if a.Silent {
			silent = append(silent, a)
		} else {
			loud = append(loud, a)
		}
	}
	var out []Message
	if len(loud) > 0 {
		out = append(out, w.message(c, loud, nil, p))
	}
	if len(silent)+len(r.Over) > 0 {
		m := w.message(c, silent, r.Over, p)
		m.Silent = true
		if r.Hush {
			m.Lines = append(m.Lines, w.hush)
		}
		out = append(out, m)
	}
	return out
}

func (w *words) message(c Connection, add, over []Alert, p Place) Message {
	var m Message
	for _, a := range add {
		m.Lines = append(m.Lines, w.line(a, w.wrong(a), p))
	}
	for _, a := range over {
		m.Lines = append(m.Lines, w.line(a, w.right[a.Kind], p))
	}
	if n := len(m.Lines) - maxLines; n > 0 {
		m.Lines = append(m.Lines[:maxLines], w.more(n))
	}
	if c.BaseURL == "" || p.Unlinked {
		return m
	}
	m.Link, m.LinkText = c.BaseURL+"/home", w.openHome
	if len(add) == 1 && len(over) == 0 {
		a := add[0]
		m.Link, m.LinkText = c.BaseURL+Path(a.Kind, a.Subject, a.Data, a.Session, a.Node), w.open
	}
	return m
}

// line is "`server` · `subject` · what is so".
func (w *words) line(a Alert, text string, p Place) string {
	var parts []string
	if p.Cluster {
		parts = append(parts, name(a.NodeName))
	}
	if a.Subject != "" && a.Kind != KindServerOffline && a.Kind != KindServerUnread {
		parts = append(parts, name(a.Subject))
	}
	return strings.Join(append(parts, text), " · ")
}

// wrong is what is so of an alert that is told, and what makes it more than
// that: that it came back, or since when it has been so if that is long.
func (w *words) wrong(a Alert) string {
	text := w.what(a)
	if a.Again {
		text += w.again
	}
	if a.Late {
		text += w.since(w.span(a.Age))
	}
	return text
}

func (w *words) what(a Alert) string {
	if a.Session != nil {
		if a.Session.Reason != "done" {
			return w.sessions[a.Session.Reason]
		}
		if a.Session.Trailing {
			return w.doneTrailing
		}
		return w.done(w.span(time.Duration(a.Session.WorkedS) * time.Second))
	}
	d := a.Data
	switch a.Kind {
	case KindContainerFailed:
		switch {
		case d.State == "dead":
			return w.dead
		case d.StartFailed:
			return w.notStarted
		case d.OOM:
			return w.oom
		}
		return w.kinds[a.Kind] + w.code(d.Code)
	case KindServiceFailed:
		return w.kinds[a.Kind] + w.code(d.Code)
	case KindDiskFull:
		if d.Percent == nil {
			return w.kinds[a.Kind]
		}
		return w.full(int(math.Round(*d.Percent)), d.Pool)
	case KindRAIDDegraded:
		if d.Pool {
			return w.pool(clean(d.State))
		}
	case KindShareDown:
		if d.State == "silent" {
			return w.shareSilent
		}
	case KindCertExpiring:
		text := w.kinds[a.Kind]
		if d.NotAfter != nil {
			text = w.cert(d.NotAfter.Sub(a.asked))
		}
		if d.RestartPanel {
			text += w.certRestart
		}
		return text
	}
	return w.kinds[a.Kind]
}

// words is a language. The web says the same of the same things
// (home.problem and home.session in its locale files).
type words struct {
	kinds, right, sessions                          map[string]string
	dead, notStarted, oom, shareSilent, certRestart string
	doneTrailing, again, hush, open, openHome       string
	leaderLost, leaderBack                          string
	minute, minutes, hour, hours, day, days         string
	code                                            func(*int) string
	full                                            func(percent int, pool bool) string
	pool, done, since                               func(string) string
	cert                                            func(left time.Duration) string
	more                                            func(int) string
}

func (w *words) span(d time.Duration) string {
	n, one, many := int(d/time.Minute), w.minute, w.minutes
	switch {
	case d >= 24*time.Hour:
		n, one, many = int(d/(24*time.Hour)), w.day, w.days
	case d >= time.Hour:
		n, one, many = int(d/time.Hour), w.hour, w.hours
	}
	if n == 1 {
		return fmt.Sprintf(one, n)
	}
	return fmt.Sprintf(many, n)
}

var korean = &words{
	kinds: map[string]string{
		KindServerOffline:       "서버가 응답하지 않아요",
		KindServerUnread:        "서버의 상태를 읽지 못하고 있어요",
		KindRAIDDegraded:        "RAID에서 디스크가 빠졌어요",
		KindDiskFull:            "디스크가 찼어요",
		KindShareDown:           "네트워크 드라이브가 마운트되지 않았어요",
		KindContainerRestarting: "컨테이너가 다시 시작을 반복해요",
		KindContainerUnhealthy:  "컨테이너 상태 검사가 실패하고 있어요",
		KindContainerFailed:     "컨테이너가 비정상 종료했어요",
		KindServiceFailed:       "서비스가 실패했어요",
		KindBackupFailed:        "예약 백업이 실패했어요",
		KindCertExpiring:        "HTTPS 인증서가 곧 만료돼요",
	},
	right: map[string]string{
		KindServerOffline:       "서버가 다시 응답해요",
		KindServerUnread:        "서버의 상태를 다시 읽고 있어요",
		KindRAIDDegraded:        "디스크 구성이 다시 정상이에요",
		KindDiskFull:            "디스크에 여유가 생겼어요",
		KindShareDown:           "네트워크 드라이브가 다시 연결됐어요",
		KindContainerRestarting: "컨테이너가 더는 다시 시작을 반복하지 않아요",
		KindContainerUnhealthy:  "컨테이너 상태 검사가 더는 실패하지 않아요",
		KindContainerFailed:     "컨테이너 문제가 해결됐어요",
		KindServiceFailed:       "서비스 문제가 해결됐어요",
		KindBackupFailed:        "예약 백업이 다시 됐어요",
		KindCertExpiring:        "HTTPS 인증서 문제가 해결됐어요",
	},
	sessions:     map[string]string{"permission": "승인을 기다려요", "question": "답을 기다려요", "error": "오류로 멈췄어요", "attention": "확인해 주세요"},
	dead:         "컨테이너가 dead 상태로 남아 있어요",
	notStarted:   "컨테이너가 시작하지 못했어요",
	oom:          "컨테이너가 메모리 부족으로 종료됐어요",
	shareSilent:  "네트워크 드라이브가 응답하지 않아요",
	certRestart:  ". 패널을 다시 시작하면 새 인증서를 써요",
	doneTrailing: "끝났어요, 뒤에서 도는 작업이 있어요",
	again:        " (다시 생겼어요)",
	hush:         "알림이 많아 당분간 소리 없이 보내요.",
	open:         "열기",
	openHome:     "홈 열기",
	leaderLost:   "매니저 과반과 끊겼어요. 이동안 다른 알림은 오지 않아요.",
	leaderBack:   "매니저들과 다시 이어졌어요. 알림이 다시 와요.",
	minute:       "%d분", minutes: "%d분", hour: "%d시간", hours: "%d시간", day: "%d일", days: "%d일",
	code: func(code *int) string {
		if code == nil {
			return ""
		}
		return fmt.Sprintf(" (종료 코드 %d)", *code)
	},
	full: func(percent int, pool bool) string {
		if pool {
			return fmt.Sprintf("ZFS 풀이 %d%% 찼어요", percent)
		}
		return fmt.Sprintf("디스크가 %d%% 찼어요", percent)
	},
	pool: func(state string) string {
		if state == "" {
			return "ZFS 풀이 정상이 아니에요"
		}
		return "ZFS 풀이 정상이 아니에요 (`" + state + "`)"
	},
	done:  func(worked string) string { return "끝났어요. " + worked + " 동안 일했어요" },
	since: func(age string) string { return " (" + age + " 전부터)" },
	cert: func(left time.Duration) string {
		switch days := int(left / (24 * time.Hour)); {
		case left <= 0:
			return "HTTPS 인증서가 만료됐어요"
		case days == 0:
			return "HTTPS 인증서가 하루 안에 만료돼요"
		default:
			return fmt.Sprintf("HTTPS 인증서가 %d일 뒤에 만료돼요", days)
		}
	},
	more: func(n int) string { return fmt.Sprintf("외 %d건", n) },
}

var english = &words{
	kinds: map[string]string{
		KindServerOffline:       "The server is offline",
		KindServerUnread:        "The server's state cannot be read",
		KindRAIDDegraded:        "A disk is missing from the RAID array",
		KindDiskFull:            "The disk is full",
		KindShareDown:           "The network drive is not mounted",
		KindContainerRestarting: "The container keeps restarting",
		KindContainerUnhealthy:  "The container is failing its health check",
		KindContainerFailed:     "The container stopped with an error",
		KindServiceFailed:       "The service failed",
		KindBackupFailed:        "The scheduled backup failed",
		KindCertExpiring:        "The HTTPS certificate expires soon",
	},
	right: map[string]string{
		KindServerOffline:       "The server is back online",
		KindServerUnread:        "The server's state can be read again",
		KindRAIDDegraded:        "The array is healthy again",
		KindDiskFull:            "The disk has room again",
		KindShareDown:           "The network drive is back",
		KindContainerRestarting: "The container no longer keeps restarting",
		KindContainerUnhealthy:  "The container no longer fails its health check",
		KindContainerFailed:     "The container's problem is over",
		KindServiceFailed:       "The service's problem is over",
		KindBackupFailed:        "The scheduled backup works again",
		KindCertExpiring:        "The HTTPS certificate's problem is over",
	},
	sessions:     map[string]string{"permission": "Waiting for approval", "question": "Waiting for an answer", "error": "Stopped by an error", "attention": "Needs a look"},
	dead:         "The container is stuck in the dead state",
	notStarted:   "The container could not start",
	oom:          "The container ran out of memory",
	shareSilent:  "The network drive does not answer",
	certRestart:  ". Restart the panel to serve the new one",
	doneTrailing: "Finished, with a job still running behind it",
	again:        " (again)",
	hush:         "Many alerts: the next ones make no sound for a while.",
	open:         "Open",
	openHome:     "Open Home",
	leaderLost:   "Cut off from most of the managers. No other alerts come while it lasts.",
	leaderBack:   "Back with the other managers. Alerts come again.",
	minute:       "%d minute", minutes: "%d minutes", hour: "%d hour", hours: "%d hours", day: "%d day", days: "%d days",
	code: func(code *int) string {
		if code == nil {
			return ""
		}
		return fmt.Sprintf(" (exit code %d)", *code)
	},
	full: func(percent int, pool bool) string {
		if pool {
			return fmt.Sprintf("The ZFS pool is %d%% full", percent)
		}
		return fmt.Sprintf("The disk is %d%% full", percent)
	},
	pool: func(state string) string {
		if state == "" {
			return "The ZFS pool is not healthy"
		}
		return "The ZFS pool is not healthy (`" + state + "`)"
	},
	done:  func(worked string) string { return "Finished after " + worked },
	since: func(age string) string { return " (for " + age + ")" },
	cert: func(left time.Duration) string {
		switch days := int(left / (24 * time.Hour)); {
		case left <= 0:
			return "The HTTPS certificate has expired"
		case days == 0:
			return "The HTTPS certificate expires within a day"
		case days == 1:
			return "The HTTPS certificate expires in 1 day"
		default:
			return fmt.Sprintf("The HTTPS certificate expires in %d days", days)
		}
	},
	more: func(n int) string { return fmt.Sprintf("and %d more", n) },
}

// LeaderLost is what a manager says that has been without a leader for a while,
// by its own copy of the connection: whoever sends the alerts is out of its
// reach, and so is what would tell that a server is off. LeaderBack is when
// there is one again.
func LeaderLost(c Connection, manager string) Message { return alone(c, manager, false) }
func LeaderBack(c Connection, manager string) Message { return alone(c, manager, true) }

func alone(c Connection, manager string, back bool) Message {
	w := korean
	if c.Lang == "en" {
		w = english
	}
	if back {
		return Message{Lines: []string{name(manager) + " · " + w.leaderBack}, Silent: true}
	}
	return Message{Lines: []string{name(manager) + " · " + w.leaderLost}}
}

// maxName is how much of a name a message shows.
const maxName = 80

func name(s string) string {
	if s = clean(s); s == "" {
		s = "?"
	}
	return "`" + s + "`"
}

// clean is a name as a message may have it: one line, no character that is not
// seen (some turn the direction of what follows them), nothing that ends its
// marks, and no longer than a line takes. Servers and sessions are named by
// whoever has a hand on them.
func clean(s string) string {
	var b strings.Builder
	n, blank := 0, false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			blank = n > 0
			continue
		case r == '`':
			r = '\''
		case !unicode.IsPrint(r):
			continue
		}
		if n == maxName {
			b.WriteRune('…')
			break
		}
		if blank {
			b.WriteByte(' ')
			blank = false
			n++
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
