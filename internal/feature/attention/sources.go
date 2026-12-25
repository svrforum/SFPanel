package attention

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/svrforum/SFPanel/internal/feature/disk"
	"github.com/svrforum/SFPanel/internal/feature/packages"
	"github.com/svrforum/SFPanel/internal/feature/services"
	"github.com/svrforum/SFPanel/internal/monitor"
	"github.com/svrforum/SFPanel/internal/notify"
)

// mdArray tells an md array from a ZFS pool, by its name.
var mdArray = regexp.MustCompile(`^md(_d)?[0-9]`)

var errNotCounted = errors.New("the updates have not been counted yet")

// certSoon is how long before its end a certificate is spoken of.
const certSoon = 14 * 24 * time.Hour

// rebootFile is there while an update waits for a restart of the host. A var
// for the tests.
var rebootFile = "/var/run/reboot-required"

// Sources is where a server reads what it has to say. A nil one is a thing this
// server does not have, and says nothing of.
type Sources struct {
	DB            *sql.DB
	Docker        func() monitor.ContainerStateClient // a bare nil without Docker
	Services      func(context.Context) ([]services.Failed, error)
	Filesystems   func(context.Context) ([]disk.Filesystem, error)
	Pools         func(context.Context) ([]disk.Pool, error)
	Shares        func(context.Context) ([]disk.ShareState, error)
	Arrays        func() ([]string, error)
	Backup        func() (enabled, failed bool, err error)
	Certificate   func(context.Context) (notAfter time.Time, restart, ok bool, err error)
	Updates       func() (p packages.Pending, known bool)
	FirewallOff   func() bool
	Without2FA    func() (int, error)                 // a manager's
	Connected     func() bool                         // a manager's: whether alerts go anywhere
	AlertsFailing func() (since time.Time, long bool) // a manager's
	Now           func() time.Time
}

func kinds(own ...string) func(string, string) bool {
	return func(kind, _ string) bool {
		for _, k := range own {
			if k == kind {
				return true
			}
		}
		return false
	}
}

// Probes are the sources there are, one beside the other.
func (s Sources) Probes() []probe {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	var out []probe
	add := func(source string, owns func(kind, subject string) bool, read func(context.Context) ([]found, error)) {
		out = append(out, probe{source, owns, read})
	}
	if s.Docker != nil {
		add(notify.SourceContainers, kinds(notify.KindContainerFailed, notify.KindContainerRestarting, notify.KindContainerUnhealthy), func(ctx context.Context) ([]found, error) {
			c := s.Docker()
			if c == nil {
				return nil, nil
			}
			list, err := c.ListContainers(ctx)
			if err != nil {
				return nil, err
			}
			// What comes with an error is true, and is not all of it.
			verdicts, err := monitor.JudgeContainers(ctx, s.DB, c, list, now())
			stacks := map[string]string{}
			for _, s := range list {
				stacks[s.ID] = s.Labels["com.docker.compose.project"]
			}
			return ofContainers(verdicts, stacks), err
		})
	}
	if s.Services != nil {
		add(notify.SourceServices, kinds(notify.KindServiceFailed), func(ctx context.Context) ([]found, error) {
			failed, err := s.Services(ctx)
			var out []found
			for _, f := range failed {
				d := notify.Data{}
				if f.Code != 0 {
					d.Code = &f.Code
				}
				out = append(out, found{kind: notify.KindServiceFailed, subject: f.Unit, at: f.Since, data: d})
			}
			return out, err
		})
	}
	disks := func(pool bool) func(string, string) bool {
		return func(kind, subject string) bool {
			return kind == notify.KindDiskFull && strings.HasPrefix(subject, "/") != pool
		}
	}
	if s.Filesystems != nil {
		add(notify.SourceFilesystems, disks(false), func(ctx context.Context) ([]found, error) {
			list, err := s.Filesystems(ctx)
			var out []found
			for _, fs := range list {
				out = append(out, full(fs.MountPoint, fs.UsePercent, false)...)
			}
			return out, err
		})
	}
	if s.Pools != nil {
		add(notify.SourceFilesystems, func(kind, subject string) bool {
			return disks(true)(kind, subject) || kind == notify.KindRAIDDegraded && !mdArray.MatchString(subject)
		}, func(ctx context.Context) ([]found, error) {
			pools, err := s.Pools(ctx)
			var out []found
			for _, p := range pools {
				out = append(out, full(p.Name, p.Capacity, true)...)
				if p.Health != "ONLINE" {
					out = append(out, found{kind: notify.KindRAIDDegraded, subject: p.Name, data: notify.Data{Pool: true, State: strings.ToLower(p.Health)}})
				}
			}
			return out, err
		})
	}
	if s.Shares != nil {
		add(notify.SourceFilesystems, kinds(notify.KindShareDown), func(ctx context.Context) ([]found, error) {
			shares, err := s.Shares(ctx)
			var out []found
			for _, sh := range shares {
				out = append(out, found{kind: notify.KindShareDown, subject: sh.Mount, data: notify.Data{State: sh.State}})
			}
			return out, err
		})
	}
	if s.Arrays != nil {
		add(notify.SourceRAID, func(kind, subject string) bool {
			return kind == notify.KindRAIDDegraded && mdArray.MatchString(subject)
		}, func(context.Context) ([]found, error) {
			arrays, err := s.Arrays()
			var out []found
			for _, name := range arrays {
				out = append(out, found{kind: notify.KindRAIDDegraded, subject: name})
			}
			return out, err
		})
	}
	if s.Backup != nil {
		add(notify.SourceBackup, kinds(notify.KindBackupFailed, notify.KindNoBackup), func(context.Context) ([]found, error) {
			enabled, failed, err := s.Backup()
			switch {
			case err != nil:
				return nil, err
			case !enabled:
				return []found{{kind: notify.KindNoBackup}}, nil
			case failed:
				return []found{{kind: notify.KindBackupFailed}}, nil
			}
			return nil, nil
		})
	}
	if s.Certificate != nil {
		add(notify.SourceCertificate, kinds(notify.KindCertExpiring), func(ctx context.Context) ([]found, error) {
			until, restart, ok, err := s.Certificate(ctx)
			if err != nil || !ok || until.Sub(now()) > certSoon {
				return nil, err
			}
			return []found{{kind: notify.KindCertExpiring, at: until.Add(-certSoon), data: notify.Data{NotAfter: &until, RestartPanel: restart}}}, nil
		})
	}
	if s.Updates != nil {
		add(notify.SourceUpdates, kinds(notify.KindUpdates, notify.KindRebootRequired), func(context.Context) ([]found, error) {
			var out []found
			if fi, err := os.Stat(rebootFile); err == nil {
				out = append(out, found{kind: notify.KindRebootRequired, at: fi.ModTime()})
			}
			p, known := s.Updates()
			if !known {
				return out, errNotCounted
			}
			if p.Total > 0 {
				out = append(out, found{kind: notify.KindUpdates, data: notify.Data{Count: p.Total, Security: p.Security}})
			}
			return out, nil
		})
	}
	// What a manager knows of the panel itself. Where one of these cannot be
	// read there is nothing to advise, and no more to say.
	add("", kinds(notify.KindFirewallOff, notify.KindNo2FA, notify.KindNoAlerts, notify.KindAlertsFailing), func(context.Context) ([]found, error) {
		var out []found
		if s.FirewallOff != nil && s.FirewallOff() {
			out = append(out, found{kind: notify.KindFirewallOff})
		}
		if s.Connected != nil && !s.Connected() {
			out = append(out, found{kind: notify.KindNoAlerts})
		}
		if s.AlertsFailing != nil {
			if since, long := s.AlertsFailing(); long {
				out = append(out, found{kind: notify.KindAlertsFailing, at: since})
			}
		}
		if s.Without2FA != nil {
			n, err := s.Without2FA()
			if err != nil {
				return out, err
			}
			if n > 0 {
				out = append(out, found{kind: notify.KindNo2FA, data: notify.Data{Count: n}})
			}
		}
		return out, nil
	})
	return out
}

func ofContainers(verdicts []monitor.ContainerVerdict, stacks map[string]string) []found {
	var out []found
	for _, v := range verdicts {
		f := found{subject: v.Name, at: v.Since, data: notify.Data{Container: v.ID, Stack: stacks[v.ID]}}
		if v.OneOff { // somebody tried something, and saw how it went
			f.level = notify.LevelNotice
		}
		switch v.Trouble {
		case monitor.TroubleFailed:
			f.kind = notify.KindContainerFailed
			f.data.OOM, f.data.StartFailed = v.OOMKilled, v.StartFailed
			if v.Dead {
				f.data.State = "dead"
			} else if v.Code != 0 {
				f.data.Code = &v.Code
			}
		case monitor.TroubleRestarting:
			f.kind = notify.KindContainerRestarting
			f.data.OOM = v.OOMKilled
		case monitor.TroubleUnhealthy:
			f.kind = notify.KindContainerUnhealthy
		default:
			continue
		}
		out = append(out, f)
	}
	return out
}

// full is how full a disk is, and the item that makes. One that is below what
// makes an item goes along all the same: a row of it may still be kept.
func full(subject string, percent float64, pool bool) []found {
	return []found{
		{kind: kindFullest, subject: subject, data: notify.Data{Percent: &percent}},
		{kind: notify.KindDiskFull, subject: subject, data: notify.Data{Percent: &percent, Pool: pool}},
	}
}
