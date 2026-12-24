package featurecluster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/cluster"
	pb "github.com/svrforum/SFPanel/internal/cluster/proto"
	"github.com/svrforum/SFPanel/internal/paneltls"
	"github.com/svrforum/SFPanel/internal/release"
)

// updateEnv is what a cluster update needs from the cluster, so its order and
// its decisions can be tested without one.
type updateEnv interface {
	IsLeader() bool
	Trigger(ctx context.Context, id string, body []byte) (status int, resp []byte, err error)
	Version(ctx context.Context, id string) (string, error)
	TransferTo(id string) error
	SelfUpdate(body []byte) (status int, resp []byte, err error)
	Sleep(d time.Duration)
	// ReachCount is how many agents manager id reaches, -1 when unknown.
	ReachCount(id string) int
}

const (
	// updateBackTimeout is how long a node may take, once its download is
	// done, to answer on the new version: the restart, the rollback
	// watchdog's ninety seconds, and a boot.
	updateBackTimeout = 4 * time.Minute
	updateBackPoll    = 5 * time.Second
)

// firstSSEError returns the message of the first SSE event in body whose step
// is "error", or "". A node's update answers 200 before it streams, so a
// checksum, signature or download failure is only in the stream.
func firstSSEError(body []byte) string {
	for _, line := range strings.Split(string(body), "\n") {
		data, ok := strings.CutPrefix(strings.TrimSpace(line), "data:")
		if !ok {
			continue
		}
		var ev struct{ Step, Message string }
		if json.Unmarshal([]byte(strings.TrimSpace(data)), &ev) == nil && ev.Step == "error" {
			if ev.Message == "" {
				return "the update failed"
			}
			return ev.Message
		}
	}
	return ""
}

// updateFailed is why a node was not updated. The page has words for the code;
// msg is for one that has none for it, for older pages and for the log.
type updateFailed struct{ code, detail, msg string }

const (
	failUnreachable = "unreachable" // the request did not get through
	failRefused     = "refused"     // detail: the HTTP status
	failTooOld      = "too_old"     // it has to be updated by hand, on the server
	failInstall     = "install"     // detail: what its own update said
	failUnread      = "unread"      // it says it is up to date and does not say on what
	failNotBack     = "not_back"    // it went to restart and has not answered since
	failRolledBack  = "rolled_back" // detail: the version it is on
)

func (f *updateFailed) Error() string { return f.msg }

// updateFailure says why an answer to an update request is a failure, or nil
// when it is not.
func updateFailure(status int, body []byte, err error) *updateFailed {
	switch {
	case err != nil:
		return &updateFailed{code: failUnreachable, msg: "request failed: " + err.Error()}
	case status >= 400:
		f := &updateFailed{code: failRefused, detail: strconv.Itoa(status), msg: fmt.Sprintf("HTTP %d", status)}
		if detail := response.SanitizeOutput(strings.TrimSpace(string(body))); detail != "" {
			f.msg += ": " + detail
		}
		// The leader sends no credential; the target signs its own loopback
		// hop, and one too old to do that answers 401/403.
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			f.code, f.detail = failTooOld, ""
			f.msg += " — the target node is likely too old to authenticate the update relay; update it locally (SSH + install.sh) for large version jumps, then it can re-join cluster updates"
		}
		return f
	}
	if said := firstSSEError(body); said != "" {
		return &updateFailed{code: failInstall, detail: said, msg: said}
	}
	return nil
}

func upToDate(body []byte) bool { return bytes.Contains(body, []byte(`"up_to_date"`)) }

// updateOne updates one node and waits for it to answer on the target
// version. It reports in emit and returns the reason it failed, or nil.
func updateOne(env updateEnv, n updateNode, body []byte, target string, emit func(map[string]interface{})) error {
	say := func(step, msg string) {
		emit(map[string]interface{}{"node_id": n.ID, "node_name": n.Name, "step": step, "message": msg})
	}
	fail := func(f *updateFailed) error {
		emit(failedEvent(n, f))
		return f
	}
	say("updating", "Starting update...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	status, resp, err := env.Trigger(ctx, n.ID, body)
	cancel()
	if f := updateFailure(status, resp, err); f != nil {
		return fail(f)
	}
	if upToDate(resp) {
		// A node from before pinned releases looks the release up itself,
		// and right after one is published that can still name the version
		// it runs: the answer is believed only from a node on the target.
		if !sameVersion(n.Version, target) {
			vctx, vcancel := context.WithTimeout(context.Background(), 10*time.Second)
			v, verr := env.Version(vctx, n.ID)
			vcancel()
			if verr != nil {
				return fail(&updateFailed{code: failUnread, msg: "answered up to date, and its version could not be read: " + verr.Error()})
			}
			if !sameVersion(v, target) {
				return fail(&updateFailed{code: failTooOld, msg: fmt.Sprintf("answered up to date but runs v%s: it does not take the release this update pins; update it locally (SSH + install.sh)", strings.TrimPrefix(v, "v"))})
			}
		}
		emit(currentEvent(n, "Already up to date"))
		return nil
	}
	say("waiting", "Waiting for the node to restart on v"+strings.TrimPrefix(target, "v")+"...")
	// last is what the latest poll heard: the old process still answers for
	// a moment after its update returns, and a node that then stays down
	// does not answer on that version.
	last := ""
	for waited := time.Duration(0); waited < updateBackTimeout; waited += updateBackPoll {
		env.Sleep(updateBackPoll)
		vctx, vcancel := context.WithTimeout(context.Background(), 10*time.Second)
		v, verr := env.Version(vctx, n.ID)
		vcancel()
		if verr != nil {
			last = ""
			continue // restarting
		}
		last = v
		if sameVersion(v, target) {
			say("online", "Back on v"+strings.TrimPrefix(v, "v"))
			return nil
		}
	}
	f := &updateFailed{code: failNotBack, msg: fmt.Sprintf("did not answer on v%s within %v", strings.TrimPrefix(target, "v"), updateBackTimeout)}
	if last != "" {
		f.code, f.detail = failRolledBack, strings.TrimPrefix(last, "v")
		f.msg += fmt.Sprintf("; it answers on v%s: the update was rolled back, or the node never restarted", f.detail)
	}
	return fail(f)
}

func failedEvent(n updateNode, f *updateFailed) map[string]interface{} {
	return map[string]interface{}{"node_id": n.ID, "node_name": n.Name, "step": "error", "code": f.code, "detail": f.detail, "message": "Update failed: " + f.msg}
}

// currentEvent is a node that needed nothing. Its step is that of one that has
// come back, as older pages know no other; the code tells them apart.
func currentEvent(n updateNode, msg string) map[string]interface{} {
	return map[string]interface{}{"node_id": n.ID, "node_name": n.Name, "step": "online", "code": "current", "message": msg}
}

// Why a run ended before every node was done. The page has words for these; the
// message beside each is for older pages and for the log.
const (
	stopLookup      = "lookup"       // the latest release could not be looked up
	stopLeaderMoved = "leader_moved" // another manager leads now
	stopWave        = "wave"         // nodes: the agents that failed; no manager was touched
	stopManager     = "manager"      // nodes: the manager that failed
	stopHandover    = "handover"     // no manager took the leadership, so the leader was left as it is
	stopLeader      = "leader"       // the leader's own update failed
)

const leadershipMoved = "Leadership moved during the update: run it again on the new leader to finish"

// runUpdatePlan runs a cluster update in plan's order and reports through
// emit. Agents go wave by wave and a wave with a failure ends the run, as
// does any manager's failure, before anything else restarts. The leader goes
// last: it hands leadership to another manager first, and with one there to
// take it does not update itself until that worked — restarting as leader
// would leave the managers without one for the whole restart.
func runUpdatePlan(env updateEnv, plan updatePlan, rel *release.Release, mode string, emit func(map[string]interface{})) (updated, failed int) {
	body, _ := json.Marshal(map[string]interface{}{"release": rel})
	target := rel.TagName
	total := len(plan.Managers)
	for _, w := range plan.Waves {
		total += len(w)
	}
	if plan.Leader != nil {
		total++
	}
	emit(map[string]interface{}{"overall": "started", "mode": mode, "total_nodes": total, "waves": len(plan.Waves), "target": target})
	for _, n := range plan.Skipped {
		emit(map[string]interface{}{"node_id": n.ID, "node_name": n.Name, "step": "skipped", "message": "Node is offline"})
	}
	for _, n := range plan.Current {
		emit(currentEvent(n, "Already on "+target))
	}
	stop := func(code, msg string, nodes ...string) (int, int) {
		ev := map[string]interface{}{"overall": "error", "code": code, "message": msg, "updated": updated, "failed": failed}
		if len(nodes) > 0 {
			ev["nodes"] = nodes
		}
		emit(ev)
		return updated, failed
	}

	for i, wave := range plan.Waves {
		if !env.IsLeader() {
			return stop(stopLeaderMoved, leadershipMoved)
		}
		names := make([]string, len(wave))
		for j, n := range wave {
			names[j] = n.Name
		}
		emit(map[string]interface{}{"wave": i + 1, "waves": len(plan.Waves), "nodes": names})
		errs := make([]error, len(wave))
		var wg sync.WaitGroup
		for j, n := range wave {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[j] = updateOne(env, n, body, target, emit)
			}()
		}
		wg.Wait()
		var bad []string
		for j, err := range errs {
			if err != nil {
				failed++
				bad = append(bad, wave[j].Name)
			} else {
				updated++
			}
		}
		if len(bad) > 0 {
			return stop(stopWave, fmt.Sprintf("Wave %d of %d failed (%s): the update stopped, and no manager was updated", i+1, len(plan.Waves), strings.Join(bad, ", ")), bad...)
		}
	}
	for _, n := range plan.Managers {
		if !env.IsLeader() {
			return stop(stopLeaderMoved, leadershipMoved)
		}
		if err := updateOne(env, n, body, target, emit); err != nil {
			failed++
			return stop(stopManager, "Rolling update stopped: "+n.Name+" failed", n.Name)
		}
		updated++
	}

	if plan.Leader == nil {
		emit(map[string]interface{}{"overall": "complete", "updated": updated, "failed": failed, "leader_restarting": false})
		return updated, failed
	}
	leader := *plan.Leader
	if !env.IsLeader() {
		return stop(stopLeaderMoved, leadershipMoved)
	}
	// Any other manager voter can take over: one this run updated, and one
	// on the target already — after a run that stopped because the handover
	// failed, that is every one of them. The one that reaches the most agents
	// goes first, so the agents keep a leader they can dial; ties go by name,
	// and an unknown reach (-1) comes last.
	var voters []updateNode
	reach := map[string]int{}
	for _, m := range append(append([]updateNode(nil), plan.Managers...), plan.Current...) {
		if m.Manager && m.Voter && m.ID != leader.ID {
			voters = append(voters, m)
			reach[m.ID] = env.ReachCount(m.ID)
		}
	}
	sort.SliceStable(voters, func(i, j int) bool {
		a, b := voters[i], voters[j]
		if reach[a.ID] != reach[b.ID] {
			return reach[a.ID] > reach[b.ID]
		}
		an, bn := a.Name, b.Name
		if an == "" {
			an = a.ID
		}
		if bn == "" {
			bn = b.ID
		}
		if an != bn {
			return an < bn
		}
		return a.ID < b.ID
	})
	if len(voters) > 0 {
		var reasons []string
		handed := false
		for _, m := range voters {
			emit(map[string]interface{}{"node_id": leader.ID, "node_name": leader.Name, "step": "transfer", "message": "Transferring leadership to " + m.Name})
			if err := env.TransferTo(m.ID); err != nil {
				reasons = append(reasons, m.Name+": "+err.Error())
				continue
			}
			handed = true
			break
		}
		if !handed {
			return stop(stopHandover, "Leadership could not be handed over ("+strings.Join(reasons, "; ")+"): the leader was not updated")
		}
		env.Sleep(2 * time.Second)
	}
	emit(map[string]interface{}{"node_id": leader.ID, "node_name": leader.Name, "step": "updating", "message": "Updating this node..."})
	status, resp, err := env.SelfUpdate(body)
	if f := updateFailure(status, resp, err); f != nil {
		failed++
		emit(failedEvent(leader, f))
		return stop(stopLeader, "The leader's own update failed: "+f.msg, leader.Name)
	}
	updated++
	restarting := !upToDate(resp)
	emit(map[string]interface{}{"overall": "complete", "updated": updated, "failed": failed, "leader_restarting": restarting})
	return updated, failed
}

// clusterUpdateEnv runs a cluster update against the real cluster.
type clusterUpdateEnv struct {
	mgr  *cluster.Manager
	self paneltls.Self
}

func (e clusterUpdateEnv) IsLeader() bool { return e.mgr.IsLeader() }

// call proxies one request to node id. The node is read from the live FSM,
// not the plan: an update runs for minutes, and a node may be removed or its
// address changed meanwhile.
func (e clusterUpdateEnv) call(ctx context.Context, id, method, path string, body []byte) (int, []byte, error) {
	node := e.mgr.GetRaft().GetFSM().GetNode(id)
	if node == nil {
		return 0, nil, errors.New("the node is no longer in the cluster")
	}
	client, err := e.mgr.GetConnPool().Get(node.GRPCAddress)
	if err != nil {
		return 0, nil, fmt.Errorf("connect: %w", err)
	}
	// Unsigned: the target's gRPC server drops any internal-proxy header and
	// signs its own loopback hop.
	resp, err := client.ProxyRequest(ctx, &pb.APIRequest{Method: method, Path: path, Body: body})
	if err != nil {
		return 0, nil, err
	}
	return int(resp.StatusCode), resp.Body, nil
}

func (e clusterUpdateEnv) Trigger(ctx context.Context, id string, body []byte) (int, []byte, error) {
	return e.call(ctx, id, http.MethodPost, orchestratedUpdatePath, body)
}

// Version asks the node itself: its heartbeats may go to another manager, or
// none, while it restarts, and the health route answers before them.
func (e clusterUpdateEnv) Version(ctx context.Context, id string) (string, error) {
	status, body, err := e.call(ctx, id, http.MethodGet, "/api/v1/health", nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("health answered HTTP %d", status)
	}
	var r struct {
		Data struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	return r.Data.Version, nil
}

func (e clusterUpdateEnv) TransferTo(id string) error { return e.mgr.GetRaft().TransferLeadership(id) }

func (e clusterUpdateEnv) ReachCount(id string) int { return e.mgr.ReachCount(id) }

// SelfUpdate asks this node's own panel to update. Raft keeps running through
// the download: the restart that follows a successful update stops it
// through the usual shutdown, and an update that fails leaves the node as it
// was, still in the cluster.
func (e clusterUpdateEnv) SelfUpdate(body []byte) (int, []byte, error) {
	client, err := e.self.HTTPClient(0)
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.self.URL(orchestratedUpdatePath), bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if sig := auth.SignProxyRequestV2(http.MethodPost, orchestratedUpdatePath); sig != "" {
		req.Header.Set(auth.InternalProxyHeaderV2, sig)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		// The stream ends when the update does, so one that breaks off
		// says nothing of how it ended: the five minutes above running out
		// cancels a slow download partway.
		return resp.StatusCode, out, fmt.Errorf("its stream broke off before the update ended: %w", err)
	}
	return resp.StatusCode, out, nil
}

func (clusterUpdateEnv) Sleep(d time.Duration) { time.Sleep(d) }
