package featuretasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/tasks"
)

// logger is made at each call, from the default logger as it is then:
// logging.Setup installs the panel's handler after this package is
// initialised, and a logger taken from the default before that writes plain
// text through the log package, every line at INFO whatever its level.
func logger() *slog.Logger { return slog.With("component", "tasks") }

// Variables so tests can shorten them.
var (
	// pollInterval is how often a running job is asked how it stands.
	pollInterval = 2 * time.Second
	// callTimeout bounds one call to a node: ProxyToNode sets none.
	callTimeout = 10 * time.Second
	// startAttempts is how many times a job is posted while its node does
	// not answer. The node keeps one job per ID, so posting again never
	// starts it twice.
	startAttempts = 3
	// lostAfter is how long a node may go without answering about a job,
	// other than a reboot, before the step's result counts as unknown.
	lostAfter = 5 * time.Minute
)

const (
	// keepRuns is how many runs the store keeps once one ends. The run
	// history page states this number (cluster.tasks.history.kept in
	// web/src/i18n/locales/*.json): change it there with it here.
	keepRuns = 200
	// maxSummary caps a step's summary in the run record: a snapshot holds
	// up to 200 nodes of 50 steps.
	maxSummary = 200
	// statusOnly asks a node for a job's state and none of its output: the
	// node reads from min(skip, size). The output stays on the node.
	statusOnly = math.MaxInt64
)

// Reasons the run record gives.
const (
	reasonQuorum       = "quorum"
	reasonProxmoxHost  = "Proxmox host"
	reasonStopped      = "stopped by the operator"
	reasonEarlierFail  = "a node failed and the run stops on failure: no further nodes were started"
	reasonNotHandedOff = "leadership could not be handed over"
)

// errAbandoned ends a runner that can no longer write the run: its context
// ended, or this node lost the leadership. The run stays as recorded for the
// next leader to take over.
var errAbandoned = errors.New("the run was left for the next leader")

// jobID is the job one step of a run is on every node: the run and the step
// are enough, as each node's jobs are recorded apart.
func jobID(runID string, step int) string { return runID + "-" + strconv.Itoa(step) }

// nodeOutcome is how one node's part of a run ended.
type nodeOutcome int

const (
	nodeDone      nodeOutcome = iota // every step succeeded, was skipped, or failed with continue_on_error
	nodeFailed                       // a step failed, or the node could not be run
	nodeStopped                      // the operator stopped the run before the node finished
	nodeQuorum                       // a reboot would have cost the managers their quorum
	nodeAbandoned                    // errAbandoned
)

// runner is one run on this leader.
type runner struct {
	ctx   context.Context
	env   runEnv
	st    runStore
	run   *cluster.RunRecord
	task  *tasks.Task
	nodes map[string]cluster.Node

	mu   sync.Mutex
	recs map[string]cluster.RunNodeRecord

	headMu sync.Mutex
	head   cluster.RunRecord
	headAt time.Time
}

// runTask runs run on this leader, wave by wave, as the plan put them in
// run.Waves: the nodes of a wave at once, each node's steps one after
// another. Each step's job ID goes into the node's record before the job is
// started, so a leader that takes the run over asks the node for that job
// rather than start it again. A failed step stops its node unless it
// continues on error; with StopOnFailure a wave with a failed node is the
// last. A run being stopped starts no new step, and a forced stop cancels
// the command jobs under way and a reboot not yet under way (cancellable).
// When the leader's own turn comes it hands the leadership over and
// returns; the next leader runs it as any manager. A run that ends writes
// how, and prunes old runs. It returns errAbandoned, with the run left as
// recorded, when its context ends or it loses the leadership.
func runTask(ctx context.Context, env runEnv, run *cluster.RunRecord) error {
	r := &runner{ctx: ctx, env: env, st: env.Store(), run: run, nodes: map[string]cluster.Node{}}
	head, recs, err := r.st.GetRun(run.ID)
	if err != nil {
		return fmt.Errorf("read run %s: %w", run.ID, err)
	}
	r.head, r.headAt, r.recs = head, env.Now(), recs
	if r.recs == nil {
		r.recs = map[string]cluster.RunNodeRecord{}
	}

	doc, err := r.st.TaskRevision(run.Rev)
	if err != nil {
		return r.finish(cluster.RunFailed, "the task's document could not be read: "+err.Error())
	}
	t, problems := tasks.Parse([]byte(doc))
	if t == nil {
		msg := "the task's document does not parse"
		if len(problems) > 0 {
			msg += fmt.Sprintf(": line %d: %s", problems[0].Line, problems[0].Message)
		}
		return r.finish(cluster.RunFailed, msg)
	}
	r.task = t
	for _, n := range env.Nodes() {
		r.nodes[n.ID] = n
	}

	failed := false
	for _, wave := range run.Waves {
		if ctx.Err() != nil || !env.IsLeader() {
			return errAbandoned
		}
		head, err := r.readHead(true)
		if err != nil {
			return errAbandoned
		}
		if head.Status == cluster.RunStopping {
			return r.stop(head)
		}
		if failed && run.StopOnFailure {
			return r.finish(cluster.RunFailed, reasonEarlierFail)
		}

		var todo []string
		for _, id := range wave {
			switch r.record(id).Status {
			case cluster.RunNodeFailed, cluster.RunNodeUnknown:
				failed = true
			case cluster.RunNodeSkipped:
				// Only a quorum refusal skips a node, and it ends the run. The
				// record is written before the run's end, so a leader that
				// takes over between the two finds the skip and no end.
				return r.finish(cluster.RunStopped, quorumStop(r.name(id)))
			case cluster.RunNodeSucceeded, cluster.RunNodeStopped:
			default:
				todo = append(todo, id)
			}
		}
		if len(todo) == 0 {
			continue
		}
		if local := env.LocalID(); slices.Contains(todo, local) {
			handed, err := r.handOver()
			if err != nil {
				return errAbandoned
			}
			if handed {
				return nil
			}
			if r.record(local).Status == cluster.RunNodeFailed {
				failed = true
				todo = slices.DeleteFunc(todo, func(id string) bool { return id == local })
			}
		}

		outcomes := r.runNodes(todo)
		quorum := ""
		for i, o := range outcomes {
			switch o {
			case nodeAbandoned:
				return errAbandoned
			case nodeFailed:
				failed = true
			case nodeQuorum:
				quorum = todo[i]
			}
		}
		if quorum != "" {
			return r.finish(cluster.RunStopped, quorumStop(r.name(quorum)))
		}
	}
	if head, err := r.readHead(true); err == nil && head.Status == cluster.RunStopping {
		return r.stop(head)
	}
	if failed {
		return r.finish(cluster.RunFailed, "")
	}
	return r.finish(cluster.RunSucceeded, "")
}

// quorumStop is why a run ended on a manager it could not reboot.
func quorumStop(name string) string {
	return fmt.Sprintf("%s: rebooting %s would leave the managers without a quorum", reasonQuorum, name)
}

// runNodes runs the nodes ids at once and returns how each ended.
func (r *runner) runNodes(ids []string) []nodeOutcome {
	outcomes := make([]nodeOutcome, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcomes[i] = r.runNode(id)
		}()
	}
	wg.Wait()
	return outcomes
}

// stop ends a stopping run. A node a former leader left under way, recorded
// running, is run first, as under that leader: its step in flight is
// followed to its end, or cancelled when the stop is forced, no new step
// starts, and a node whose steps had all ended is closed from its record —
// rather than left running in an ended run.
func (r *runner) stop(head cluster.RunRecord) error {
	var todo []string
	for _, id := range r.run.Nodes {
		if r.record(id).Status == cluster.RunNodeRunning {
			todo = append(todo, id)
		}
	}
	if slices.Contains(r.runNodes(todo), nodeAbandoned) {
		return errAbandoned
	}
	return r.finish(cluster.RunStopped, stopReason(head))
}

func stopReason(head cluster.RunRecord) string {
	if head.Reason != "" {
		return head.Reason
	}
	return reasonStopped
}

func (r *runner) name(id string) string {
	if n, ok := r.nodes[id]; ok && n.Name != "" {
		return n.Name
	}
	return id
}

// readHead is the run's head as recorded. A fresh read goes to the store;
// otherwise one read within the poll interval is reused, so the nodes of a
// wave polling at once do not each read the store.
func (r *runner) readHead(fresh bool) (cluster.RunRecord, error) {
	r.headMu.Lock()
	defer r.headMu.Unlock()
	now := r.env.Now()
	if !fresh && now.Sub(r.headAt) < pollInterval {
		return r.head, nil
	}
	head, _, err := r.st.GetRun(r.run.ID)
	if err != nil {
		return cluster.RunRecord{}, err
	}
	r.head, r.headAt = head, now
	return head, nil
}

// headMu is held around every read-modify-write of a run's head on this
// node: the engine's (putHead, resumeHandedOver) and the operator's stop.
// The store has no compare-and-swap, so a stop written between the engine's
// read and its write would be overwritten and lost. Every head write is the
// leader's, so one lock in its process is enough. It is held only around the
// read and the write, never across a node call or a leadership handover.
var headMu sync.Mutex

// putHead writes the run's head with change applied to its latest record.
func (r *runner) putHead(change func(h *cluster.RunRecord)) error {
	headMu.Lock()
	defer headMu.Unlock()
	head, err := r.readHead(true)
	if err != nil {
		return err
	}
	change(&head)
	if err := r.st.PutRun(head); err != nil {
		return err
	}
	r.headMu.Lock()
	r.head = head
	r.headMu.Unlock()
	return nil
}

// handOver is the leader's turn: it marks the run handing over and hands the
// leadership to another manager voter, which takes the run over. With none
// to take it the run goes back to running and the leader runs its own
// steps; one that could not be handed to fails the leader's part of the run,
// as running steps that may restart the leader would leave the managers
// without one.
func (r *runner) handOver() (handed bool, err error) {
	if err := r.putHead(func(h *cluster.RunRecord) {
		if h.Status == cluster.RunRunning {
			h.Status = cluster.RunHandingOver
		}
	}); err != nil {
		return false, err
	}
	if head, _ := r.readHead(false); head.Status != cluster.RunHandingOver {
		return false, nil // being stopped: the node's own steps see it
	}
	target, herr := r.env.HandOver()
	if target != "" && herr == nil {
		logger().Info("task run handed over with the leadership", "run", r.run.ID, "to", target)
		return true, nil
	}
	if err := r.putHead(func(h *cluster.RunRecord) {
		if h.Status == cluster.RunHandingOver {
			h.Status = cluster.RunRunning
		}
	}); err != nil {
		return false, err
	}
	if herr != nil {
		local := r.env.LocalID()
		rec := r.newRecord(local)
		rec.Status, rec.Reason = cluster.RunNodeFailed, reasonNotHandedOff+" to "+r.name(target)+": "+herr.Error()
		if err := r.write(local, rec); err != nil {
			return false, err
		}
		logger().Warn("task run could not hand the leadership over", "run", r.run.ID, "to", target, "error", herr)
	}
	return false, nil
}

// record is node id's latest record.
func (r *runner) record(id string) cluster.RunNodeRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.recs[id]
}

// newRecord is node id's latest record with a step for every step of the
// task. In a rerun, the steps before the node's start step (StartAt) are
// recorded as they ended in the run it reruns: succeeded, there.
func (r *runner) newRecord(id string) cluster.RunNodeRecord {
	rec := r.record(id)
	steps := make([]cluster.RunStepRecord, len(r.task.Steps))
	copy(steps, rec.Steps)
	start := r.run.StartAt[id]
	for i := range steps {
		switch {
		case i < start && (steps[i].Status == "" || steps[i].Status == cluster.RunStepPending):
			steps[i] = cluster.RunStepRecord{Status: cluster.RunStepSucceeded, Summary: "succeeded in run " + r.run.RerunOf}
		case steps[i].Status == "":
			steps[i].Status = cluster.RunStepPending
		}
	}
	rec.Steps = steps
	return rec
}

// inFlight reports whether step status is one a leader recorded as started
// and never saw end: a leader that takes the run over follows that job.
func inFlight(status string) bool {
	return status == cluster.RunStepStarting || status == cluster.RunStepRunning
}

// write records node id's part of the run.
func (r *runner) write(id string, rec cluster.RunNodeRecord) error {
	rec.Steps = slices.Clone(rec.Steps)
	r.mu.Lock()
	r.recs[id] = rec
	r.mu.Unlock()
	return r.st.PutRunNode(r.run.ID, id, rec)
}

// fail ends node id's part of the run with why.
func (r *runner) fail(id string, rec cluster.RunNodeRecord, status, reason string) nodeOutcome {
	rec.Status, rec.Reason = status, reason
	if err := r.write(id, rec); err != nil {
		return nodeAbandoned
	}
	switch status {
	case cluster.RunNodeStopped:
		return nodeStopped
	case cluster.RunNodeSkipped:
		return nodeQuorum
	}
	return nodeFailed
}

// runNode runs node id's steps in order, from the first that has not ended.
// A step a former leader started is followed to its end first, whatever the
// node's health: it may be rebooting, and its job is under way either way.
// Its agent steps take the connection values saved when its turn comes; an
// agent with none fails the node.
func (r *runner) runNode(id string) nodeOutcome {
	rec := r.newRecord(id)
	if out, closed := r.closeFromRecord(id, rec); closed {
		return out
	}
	n, ok := r.nodes[id]
	resuming := slices.ContainsFunc(rec.Steps, func(s cluster.RunStepRecord) bool { return inFlight(s.Status) })
	switch {
	case !ok:
		return r.fail(id, rec, cluster.RunNodeFailed, "the node is no longer in the cluster")
	case resuming:
	case id != r.env.LocalID() && r.env.Health()[id] != cluster.StatusOnline:
		return r.fail(id, rec, cluster.RunNodeFailed, "the node was offline when its turn came")
	case r.env.Unreachable(id):
		return r.fail(id, rec, cluster.RunNodeFailed, "this leader does not reach the node")
	}
	agents, err := agentSettingsFor(r.env, r.task)
	if err != nil {
		return r.fail(id, rec, cluster.RunNodeFailed, err.Error())
	}
	specs, err := renderNode(r.task, r.run.Inputs, n, agents)
	if err != nil {
		return r.fail(id, rec, cluster.RunNodeFailed, err.Error())
	}
	rec.Status, rec.Reason = cluster.RunNodeRunning, ""
	if err := r.write(id, rec); err != nil {
		return nodeAbandoned
	}

	for i, spec := range specs {
		resume := inFlight(rec.Steps[i].Status)
		if !resume && rec.Steps[i].Status != cluster.RunStepPending {
			continue // ended before
		}
		if r.ctx.Err() != nil {
			return nodeAbandoned
		}
		spec.ID, spec.RunID = jobID(r.run.ID, i), r.run.ID
		if rec.Steps[i].Status == cluster.RunStepStarting {
			switch r.askStarting(id, &rec, i, &spec) {
			case startingFresh:
				resume = false
			case startingAbandoned:
				return nodeAbandoned
			}
		}
		head, err := r.readHead(true)
		if err != nil {
			return nodeAbandoned
		}
		// A step under way is followed to its end, as a stop leaves a
		// running job to finish; the quorum was judged as it started.
		if !resume && head.Status == cluster.RunStopping {
			return r.fail(id, rec, cluster.RunNodeStopped, stopReason(head))
		}
		spec.Confirmed = slices.Contains(r.run.Confirmed, i)

		if !resume && spec.Kind == tasks.StepReboot && n.IsManager() && !r.quorumWithout(id) {
			rec.Steps[i] = cluster.RunStepRecord{Status: cluster.RunStepSkipped, Summary: reasonQuorum, EndedAt: r.env.Now().UTC()}
			logger().Warn("task run skipped a manager's reboot: quorum", "run", r.run.ID, "node", id)
			return r.fail(id, rec, cluster.RunNodeSkipped, reasonQuorum)
		}

		res := r.runStep(id, &rec, i, spec)
		switch res {
		case stepAbandoned:
			return nodeAbandoned
		case stepDone:
			continue
		case stepBusy:
			return r.fail(id, rec, cluster.RunNodeFailed, rec.Reason)
		case stepCancelled:
			return r.fail(id, rec, cluster.RunNodeStopped, reasonStopped)
		case stepUnknown:
			return r.fail(id, rec, cluster.RunNodeUnknown, fmt.Sprintf("step %d: %s", i+1, rec.Steps[i].Summary))
		case stepFailed:
			if r.task.Steps[i].ContinueOnError {
				continue
			}
			return r.fail(id, rec, cluster.RunNodeFailed, fmt.Sprintf("step %d (%s) failed", i+1, stepName(r.task.Steps[i])))
		}
	}
	rec.Status, rec.Reason = cluster.RunNodeSucceeded, ""
	if err := r.write(id, rec); err != nil {
		return nodeAbandoned
	}
	return nodeDone
}

// closeFromRecord ends node id's part of the run from its own record, before
// anything runs. A leader writes a step's end and then its node's end, so one
// lost between the two leaves the node running with the step ended; the
// leader that takes over must not run the steps after one that stopped the
// node. The recorded steps are read in order up to the first not yet ended:
// one failed without continue_on_error ends the node failed, one unknown
// ends it unknown, one cancelled ends it stopped. A node whose every step has
// ended, with none of those, ends succeeded whatever its health, as no step
// is left to post. closed says the node was ended here.
func (r *runner) closeFromRecord(id string, rec cluster.RunNodeRecord) (nodeOutcome, bool) {
	for i, s := range rec.Steps {
		switch s.Status {
		case cluster.RunStepFailed:
			if !r.task.Steps[i].ContinueOnError {
				return r.fail(id, rec, cluster.RunNodeFailed, fmt.Sprintf("step %d (%s) failed", i+1, stepName(r.task.Steps[i]))), true
			}
		case cluster.RunStepUnknown:
			return r.fail(id, rec, cluster.RunNodeUnknown, fmt.Sprintf("step %d: %s", i+1, s.Summary)), true
		case cluster.RunStepCancelled:
			return r.fail(id, rec, cluster.RunNodeStopped, reasonStopped), true
		case cluster.RunStepSucceeded, cluster.RunStepSkipped:
		default: // pending, or in flight: the node has steps to run or follow
			return 0, false
		}
	}
	rec.Status, rec.Reason = cluster.RunNodeSucceeded, ""
	if err := r.write(id, rec); err != nil {
		return nodeAbandoned, true
	}
	return nodeDone, true
}

func stepName(s tasks.Step) string {
	if s.Name != "" {
		return s.Name
	}
	return s.Kind
}

// quorumWithout reports whether the manager voters online by live health,
// node id left out, are still a majority of all manager voters. A lone voter
// has no other manager to keep a quorum for: it reboots, and the run goes on
// once it is back.
func (r *runner) quorumWithout(id string) bool {
	health := r.env.Health()
	voters, online, voter := 0, 0, false
	for _, n := range r.env.Nodes() {
		if !n.IsManager() || n.Role != cluster.RoleVoter {
			continue
		}
		voters++
		switch {
		case n.ID == id:
			voter = true
		case health[n.ID] == cluster.StatusOnline:
			online++
		}
	}
	if voter && voters == 1 {
		return true
	}
	return online >= voters/2+1
}

// startingAnswer is what a takeover learns of a step recorded starting
// (askStarting).
type startingAnswer int

const (
	startingRepost    startingAnswer = iota // the node did not answer: post it again, with the recorded ID
	startingFollow                          // the node has the job: follow it
	startingFresh                           // the node has no such job: the post never arrived
	startingAbandoned                       // errAbandoned
)

// askStarting asks node id for step i's job, recorded starting by a former
// leader, before it is posted again: the post may never have arrived, and a
// step that never started is judged as a new one — the stop and a manager's
// quorum apply to it. A job the node has is recorded running and followed. A
// step the node has no job for goes back to pending, its job to be posted
// with the recorded ID. A node that does not answer leaves the step to be
// posted again, as the node keeps one job per ID.
func (r *runner) askStarting(id string, rec *cluster.RunNodeRecord, i int, spec *tasks.JobSpec) startingAnswer {
	step := &rec.Steps[i]
	if step.JobID != "" {
		spec.ID = step.JobID
	}
	ctx, cancel := context.WithTimeout(r.ctx, callTimeout)
	_, err := r.env.GetJob(ctx, id, spec.ID, statusOnly)
	cancel()
	switch {
	case err == nil:
		step.Status = cluster.RunStepRunning
		if step.StartedAt.IsZero() {
			step.StartedAt = r.env.Now().UTC()
		}
	case refusalCode(err) == response.ErrTaskJobNotFound:
		*step = cluster.RunStepRecord{Status: cluster.RunStepPending}
	default:
		return startingRepost
	}
	if err := r.write(id, *rec); err != nil {
		return startingAbandoned
	}
	if step.Status == cluster.RunStepPending {
		return startingFresh
	}
	return startingFollow
}

// stepResult is how one step ended.
type stepResult int

const (
	stepDone      stepResult = iota // succeeded, or skipped by the node's own rule
	stepFailed                      // refused, or the job failed
	stepBusy                        // the node is running another run's job
	stepCancelled                   // a forced stop cancelled the job
	stepUnknown                     // the node no longer says how the job ended
	stepAbandoned                   // errAbandoned
)

// runStep runs step i on node id: it records the step starting with its job
// ID, starts the job, and asks how it stands every pollInterval until it
// ends. A step a former leader recorded is the job it recorded, by that ID
// and from when it started: one still recorded starting once runNode asked
// the node about it (askStarting) is one the node did not answer for, and is
// posted again, as the node returns the job it has for the ID; one recorded
// running is only asked about, as the node took it, and one the node no
// longer has is unknown, not started again.
func (r *runner) runStep(id string, rec *cluster.RunNodeRecord, i int, spec tasks.JobSpec) stepResult {
	step := &rec.Steps[i]
	if inFlight(step.Status) {
		if step.JobID != "" {
			spec.ID = step.JobID
		}
		if step.StartedAt.IsZero() {
			step.StartedAt = r.env.Now().UTC()
		}
	} else {
		*step = cluster.RunStepRecord{Status: cluster.RunStepStarting, JobID: spec.ID, StartedAt: r.env.Now().UTC()}
		// Recorded before the job is posted: a leader that takes over after
		// the post asks for this ID, and the node has one job per ID.
		if err := r.write(id, *rec); err != nil {
			return stepAbandoned
		}
	}

	if step.Status == cluster.RunStepRunning {
		view := tasks.JobView{ID: spec.ID, Kind: spec.Kind, Status: tasks.JobRunning}
		if spec.Kind == tasks.StepReboot {
			view.Status = tasks.JobRebooting
		}
		return r.follow(id, rec, i, spec, view)
	}

	view, err := r.start(id, spec)
	if err != nil {
		if r.ctx.Err() != nil {
			return stepAbandoned
		}
		res := stepFailed
		var ref *jobRefusal
		switch {
		case errors.As(err, &ref) && ref.Code == response.ErrTaskRebootPVEHost && spec.Kind == tasks.StepReboot:
			// The design reboots no Proxmox host: the VMs on it stop too.
			r.endStep(step, cluster.RunStepSkipped, reasonProxmoxHost, false)
			skippedBy(step, ref)
			res = stepDone
		case errors.As(err, &ref) && ref.Code == response.ErrServerAgentSkipped && spec.Kind == tasks.StepAgent:
			// The node leaves an agent it must not touch alone, and says why.
			r.endStep(step, cluster.RunStepSkipped, ref.Message, false)
			skippedBy(step, ref)
			res = stepDone
		case errors.As(err, &ref) && ref.Code == response.ErrTaskNodeBusy:
			r.endStep(step, cluster.RunStepFailed, err.Error(), false)
			rec.Reason = fmt.Sprintf("busy with job %s of run %s (%s)", ref.Details["job_id"], ref.Details["run_id"], ref.Details["task"])
			res = stepBusy
		case ref != nil:
			r.endStep(step, cluster.RunStepFailed, err.Error(), false)
		default:
			// The node did not answer: the job may have started.
			r.endStep(step, cluster.RunStepUnknown, "the node did not answer: "+err.Error(), false)
			res = stepUnknown
		}
		if err := r.write(id, *rec); err != nil {
			return stepAbandoned
		}
		return res
	}

	step.Status = cluster.RunStepRunning
	if err := r.write(id, *rec); err != nil {
		return stepAbandoned
	}
	return r.follow(id, rec, i, spec, view)
}

// skippedBy records the node's refusal that skipped step — its code, and its
// facts, each cut to maxSummary bytes as a summary is — for the screen to
// word the skip in the operator's language.
func skippedBy(step *cluster.RunStepRecord, ref *jobRefusal) {
	step.Code = ref.Code
	step.Details = nil
	for k, v := range ref.Details {
		if step.Details == nil {
			step.Details = make(map[string]string, len(ref.Details))
		}
		step.Details[k] = capSummary(v)
	}
}

// endStep records how step ended, now.
func (r *runner) endStep(step *cluster.RunStepRecord, status, summary string, changed bool) {
	step.Status, step.Summary, step.Changed, step.EndedAt = status, capSummary(summary), changed, r.env.Now().UTC()
}

// follow waits for step i's job on node id to end, from view, and records
// how it ended.
func (r *runner) follow(id string, rec *cluster.RunNodeRecord, i int, spec tasks.JobSpec, view tasks.JobView) stepResult {
	step := &rec.Steps[i]
	view, res := r.wait(id, spec, view, step.StartedAt)
	if res == stepAbandoned {
		return stepAbandoned
	}
	if res == stepUnknown {
		r.endStep(step, cluster.RunStepUnknown, view.Summary, false)
	} else {
		switch view.Status {
		case tasks.JobSucceeded:
			r.endStep(step, cluster.RunStepSucceeded, view.Summary, view.Changed)
		case tasks.JobFailed:
			r.endStep(step, cluster.RunStepFailed, failSummary(view), view.Changed)
			res = stepFailed
		case tasks.JobCancelled:
			r.endStep(step, cluster.RunStepCancelled, view.Summary, view.Changed)
			res = stepCancelled
		default: // interrupted, or a status this leader does not know
			r.endStep(step, cluster.RunStepUnknown, "the job's result is not known ("+view.Status+")", view.Changed)
			res = stepUnknown
		}
	}
	if err := r.write(id, *rec); err != nil {
		return stepAbandoned
	}
	return res
}

// start posts the job, again while the node does not answer: the node keeps
// one job per ID, so a post that arrived is not run twice.
func (r *runner) start(id string, spec tasks.JobSpec) (tasks.JobView, error) {
	var err error
	for attempt := 0; attempt < startAttempts; attempt++ {
		if attempt > 0 {
			r.env.Sleep(pollInterval)
		}
		if r.ctx.Err() != nil {
			return tasks.JobView{}, r.ctx.Err()
		}
		ctx, cancel := context.WithTimeout(r.ctx, callTimeout)
		var v tasks.JobView
		v, err = r.env.StartJob(ctx, id, spec, r.run.StartedBy)
		cancel()
		var ref *jobRefusal
		if err == nil || errors.As(err, &ref) {
			return v, err
		}
	}
	return tasks.JobView{}, err
}

// active reports whether a job is still under way on its node.
func active(status string) bool {
	return status == tasks.JobRunning || status == tasks.JobRebooting
}

// cancellable reports whether a forced stop cancels a job of kind: a command
// (its unit is stopped) and a reboot not yet under way (its timer is). A
// package, service, file or stack job is left to end, as cutting apt short
// can leave dpkg broken.
func cancellable(kind string) bool {
	return kind == tasks.StepCommand || kind == tasks.StepReboot
}

// wait asks node id how job spec stands until it ends. A reboot is waited
// for until its wait runs out, through the node not answering while it
// boots; any other job until the node has not answered for lostAfter. A run
// stopped by force cancels a command job, or a reboot not yet under way,
// once (cancellable).
func (r *runner) wait(id string, spec tasks.JobSpec, view tasks.JobView, started time.Time) (tasks.JobView, stepResult) {
	var rebootBy time.Time
	if spec.Kind == tasks.StepReboot {
		wait := tasks.DefaultRebootWait
		if spec.Reboot != nil && spec.Reboot.Wait > 0 {
			wait = spec.Reboot.Wait
		}
		rebootBy = started.Add(wait)
	}
	lastHeard := r.env.Now()
	cancelled := false
	for active(view.Status) {
		if r.ctx.Err() != nil {
			return view, stepAbandoned
		}
		r.env.Sleep(pollInterval)
		if !cancelled && cancellable(spec.Kind) {
			if head, err := r.readHead(false); err == nil && head.Status == cluster.RunStopping && head.Force {
				// Under the name of the operator who stopped the run, which
				// the node's audit row carries.
				by := head.StoppedBy
				if by == "" {
					by = r.run.StartedBy
				}
				ctx, cancel := context.WithTimeout(r.ctx, callTimeout)
				err := r.env.CancelJob(ctx, id, spec.ID, true, by)
				cancel()
				if err == nil {
					cancelled = true
					logger().Info("task run cancelled a job: forced stop", "run", r.run.ID, "node", id, "job", spec.ID)
				}
			}
		}
		ctx, cancel := context.WithTimeout(r.ctx, callTimeout)
		v, err := r.env.GetJob(ctx, id, spec.ID, statusOnly)
		cancel()
		now := r.env.Now()
		if err == nil {
			view, lastHeard = v, now
			if spec.Kind == tasks.StepReboot && view.Status == tasks.JobRebooting && !now.Before(rebootBy) {
				return failedView(view, fmt.Sprintf("did not come back within %v", rebootBy.Sub(started))), stepDone
			}
			continue
		}
		if r.ctx.Err() != nil {
			return view, stepAbandoned
		}
		if refusalCode(err) == response.ErrTaskJobNotFound {
			return tasks.JobView{Summary: "the node has no record of the job"}, stepUnknown
		}
		if spec.Kind == tasks.StepReboot {
			if !now.Before(rebootBy) {
				return failedView(view, fmt.Sprintf("did not come back within %v", rebootBy.Sub(started))), stepDone
			}
			continue // booting
		}
		if now.Sub(lastHeard) >= lostAfter {
			return tasks.JobView{Summary: "the node stopped answering: " + err.Error()}, stepUnknown
		}
	}
	return view, stepDone
}

// failedView is view ended failed with summary.
func failedView(view tasks.JobView, summary string) tasks.JobView {
	view.Status, view.Summary = tasks.JobFailed, summary
	return view
}

// failSummary is what a failed job's step says: the node's summary, else its
// exit code.
func failSummary(v tasks.JobView) string {
	if v.Summary != "" {
		return v.Summary
	}
	if v.ExitCode != nil {
		return fmt.Sprintf("exit code %d", *v.ExitCode)
	}
	return "failed"
}

// capSummary cuts s to maxSummary bytes, at a character boundary.
func capSummary(s string) string {
	if len(s) <= maxSummary {
		return s
	}
	cut := maxSummary
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// finish ends the run: every node not yet started is recorded stopped, with
// why, and the head with status, reason and the time; then old runs are
// pruned.
func (r *runner) finish(status, reason string) error {
	nodeReason := reason
	if nodeReason == "" {
		nodeReason = "the run ended before the node's turn"
	}
	for _, id := range r.run.Nodes {
		rec := r.record(id)
		if rec.Status != "" && rec.Status != cluster.RunNodePending {
			continue
		}
		if r.task != nil {
			rec = r.newRecord(id)
		}
		rec.Status, rec.Reason = cluster.RunNodeStopped, nodeReason
		if err := r.write(id, rec); err != nil {
			return errAbandoned
		}
	}
	if err := r.putHead(func(h *cluster.RunRecord) {
		h.Status, h.Reason, h.EndedAt = status, reason, r.env.Now().UTC()
	}); err != nil {
		return errAbandoned
	}
	logger().Info("task run ended", "run", r.run.ID, "task", r.run.TaskName, "status", status, "reason", reason)
	if err := r.st.PruneRuns(keepRuns); err != nil {
		logger().Warn("pruning task runs", "error", err)
	}
	return nil
}
