package notify

import "net/url"

// Path is the page of the panel an alert is looked at on. The pages of a server
// name it (node) in a cluster, the list of servers does not. The web has the
// same table in lib/attention.ts, and testdata/links.json holds both to it.
func Path(kind, subject string, data Data, session *SessionItem, node string) string {
	path := ownPath(kind, subject, data, session)
	if node == "" || kind == KindServerOffline {
		return path
	}
	return withQuery(path, "node", node)
}

func ownPath(kind, subject string, data Data, session *SessionItem) string {
	switch kind {
	case KindSessionAsks, KindSessionDone:
		if session != nil {
			return withQuery("/terminal", "session", session.ID)
		}
		return "/terminal"
	case KindContainerFailed, KindContainerRestarting, KindContainerUnhealthy:
		if data.Container == "" {
			return "/docker/containers"
		}
		return withQuery(withQuery("/docker/containers", "container", data.Container), "tab", "logs")
	case KindServiceFailed:
		return withQuery("/services", "service", subject)
	case KindDiskFull:
		if data.Pool {
			return "/disk/overview"
		}
		return withQuery("/disk/usage", "path", subject)
	case KindRAIDDegraded:
		if data.Pool {
			return "/disk/overview"
		}
		return "/disk/raid"
	case KindShareDown:
		return "/disk/network-shares"
	case KindBackupFailed, KindNoBackup:
		return "/settings?tab=system"
	case KindCertExpiring:
		return "/settings?tab=https"
	case KindAlertsFailing, KindNoAlerts:
		return "/settings?tab=alerts"
	case KindNo2FA:
		return "/settings"
	case KindUpdates:
		return "/packages"
	case KindRebootRequired:
		return "/terminal"
	case KindFirewallOff:
		return "/firewall/rules"
	case KindServerOffline:
		return "/cluster/nodes?status=offline"
	}
	return "/dashboard" // KindServerUnread, and what nobody has a page for
}

func withQuery(path, key, value string) string {
	sep := "?"
	for _, r := range path {
		if r == '?' {
			sep = "&"
		}
	}
	return path + sep + key + "=" + url.QueryEscape(value)
}
