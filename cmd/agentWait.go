/*
The MIT License (MIT)
Copyright (c) 2020 - 2026 Reliza Incorporated (Reliza (tm), https://reliza.io)
Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:
The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.
THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/

package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

// Waiting for work without spending turns (task RD2-32). An idle agent that polls spends a model
// turn per poll, and most polls are empty. `rearm agent wait` runs in the background of the
// agent's harness, costs nothing while it waits, and exits only when there is something to do:
// 0 with the work, 2 on the heartbeat timeout (re-arm), 1 after --max-failures failed polls in a row
// (two by default). --timeout 0 never times out: every exit of such a wait is something to act on.

const (
	waitExitWork    = 0
	waitExitError   = 1
	waitExitTimeout = 2
	// waitIntervalFloor keeps the loops of several agents on one host inside the ingress limit of
	// about 50 commands per 30 s: a worker makes one request a poll (three with --watch), a coordinator
	// three or four.
	waitIntervalFloor = 30
	// waitMaxFailuresDefault is the failed polls in a row that end a wait: one is retried.
	waitMaxFailuresDefault = 2
	// waitKeptEventsMax is how many INFO and ALERT events a coordinator's run keeps to print. A run
	// with no deadline (--timeout 0) can read for days without waking; past this it drops the oldest
	// and prints how many as eventsDropped, and they stay on the board's event log.
	waitKeptEventsMax = 200
)

var (
	waitSession     string
	waitBoard       string
	waitRoles       []string
	waitCoordinator bool
	waitAfter       int64
	waitInterval    int
	waitTimeout     time.Duration
	waitState       string
	waitWatch       bool
	waitMaxFailures int
	waitChanges     string
	waitOfferQuiet  time.Duration
)

// waitOpts is what one run of the loop was asked for.
type waitOpts struct {
	session     string
	board       string
	roles       []string
	coordinator bool
	after       int64
	interval    time.Duration
	// timeout 0 is no deadline: the loop polls until there is work or the polls keep failing.
	timeout   time.Duration
	statePath string
	// maxFailures is how many failed polls in a row end the wait with exit 1.
	maxFailures int
	// watch widens a worker's wake (task RD4-3): see agentWaitWatch.go.
	watch bool
	// changes is which changes a watch wakes on; watching() makes "" own.
	changes watchChanges
	// offerQuiet is how long a watch does not wake again on an offer it reported; 0 wakes on every poll
	// that brings one.
	offerQuiet time.Duration
}

// waitClient is the board as the loop reads it; the real one sends the CLI's operations, a test
// hands in a fake.
type waitClient interface {
	next(session, board string, roles []string) (interface{}, error)
	events(board string, after *int64, since string) (eventPage, error)
	snapshot(board string) ([]map[string]interface{}, error)
	touch(session string) error
	mergeBy(board string) (string, error)
	delivering(board string) ([]map[string]interface{}, error)
}

// waitClock is time as the loop sees it, so a test runs a four-hour timeout in no time.
type waitClock interface {
	now() time.Time
	sleep(d time.Duration)
}

type realClock struct{}

func (realClock) now() time.Time        { return time.Now() }
func (realClock) sleep(d time.Duration) { time.Sleep(d) }

// waitOptsOf checks the flags. The interval has a floor; the board is required for a coordinator.
func waitOptsOf(session, board string, roles []string, coordinator bool, after int64, interval int,
	timeout time.Duration, statePath string) (waitOpts, error) {
	if strings.TrimSpace(session) == "" {
		return waitOpts{}, fmt.Errorf("--session is required: the session whose work to wait for")
	}
	if interval < waitIntervalFloor {
		return waitOpts{}, fmt.Errorf("interval is %d s or more", waitIntervalFloor)
	}
	if timeout < 0 {
		return waitOpts{}, fmt.Errorf("--timeout is 0 (no deadline) or positive, e.g. 4h")
	}
	if coordinator && strings.TrimSpace(board) == "" {
		return waitOpts{}, fmt.Errorf("--coordinator needs --board: the board whose seat you hold")
	}
	if coordinator && len(roles) > 0 {
		return waitOpts{}, fmt.Errorf("--role is a worker's; a coordinator waits on the board, not on roles")
	}
	if coordinator && statePath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return waitOpts{}, fmt.Errorf("no home directory for the state file; pass --state: %v", err)
		}
		statePath = filepath.Join(home, ".rearm", "wait-"+board+".json")
	}
	return waitOpts{session: session, board: board, roles: roles, coordinator: coordinator, after: after,
		interval: time.Duration(interval) * time.Second, timeout: timeout, statePath: statePath,
		maxFailures: waitMaxFailuresDefault}, nil
}

// failingAfter sets how many failed polls in a row end the wait.
func (o waitOpts) failingAfter(n int) (waitOpts, error) {
	if n < 1 {
		return waitOpts{}, fmt.Errorf("--max-failures is 1 or more")
	}
	o.maxFailures = n
	return o, nil
}

// traced says whether the shell traces commands: credentials are in the environment, and a traced
// loop would print them into the agent's transcript on every poll.
func traced(shellopts string) bool {
	for _, o := range strings.Split(shellopts, ":") {
		if o == "xtrace" {
			return true
		}
	}
	return false
}

// runWait polls until there is work, the timeout passes (never with timeout 0), or maxFailures polls
// in a row fail, and returns the exit code. What it prints goes to out, one JSON document.
func runWait(o waitOpts, c waitClient, clk waitClock, out io.Writer) int {
	deadline := clk.now().Add(o.timeout)
	maxFailures := o.maxFailures
	if maxFailures < 1 {
		// A waitOpts not built by waitOptsOf (its zero value) fails as the default does.
		maxFailures = waitMaxFailuresDefault
	}
	var coord *coordinatorWait
	if o.coordinator {
		coord = &coordinatorWait{opts: o}
		// Where the event cursor starts (RD2-32 T-1): --after when given; else where the last run
		// stopped, kept in --state, so what was posted while the coordinator worked its turn is read;
		// else from now, the first time on this host.
		st := readWaitState(o.statePath)
		switch {
		case o.after > 0:
			a := o.after
			coord.after = &a
		case st.After != nil:
			coord.after = st.After
		case st.Since != "":
			coord.since = st.Since
		default:
			coord.since = clk.now().UTC().Format(time.RFC3339)
		}
	}
	var watch *workerWatch
	if o.watch {
		watch = newWorkerWatch(o, clk)
	}
	// A worker is told which queued tasks the same-agent rule keeps from it (task TPF-392); a coordinator never.
	var notice *barredNotice
	reader, reads := c.(barredReader)
	if coord == nil && reads {
		notice = newBarredNotice(o.session)
	}
	watchObject := func(offer interface{}) map[string]interface{} {
		obj := watch.object(offer)
		notice.addTo(obj)
		return obj
	}
	failures := 0
	for {
		var done bool
		var result interface{}
		var err error
		if coord != nil {
			done, result, err = coord.poll(c)
		} else {
			result, err = c.next(o.session, o.board, o.roles)
			done = err == nil && result != nil
			if err == nil && result == nil && notice != nil && notice.due(clk.now()) {
				// Only after a poll that brought no offer; it never ends the wait and never fails the poll.
				notice.read(reader, o.board, o.roles, clk.now())
			}
			if watch != nil && err == nil {
				// A watch reads the board after an offer too (task RD4-16), so the state keeps the changes and
				// questions this exit prints, and it prints the watch object with the offer inside it. An offer
				// still wins: it ends the wait even when that read fails.
				woke, werr := watch.poll(c)
				// A failed read wakes on the offer, repeat or not: the watch cannot tell what the session holds.
				if done && werr == nil && !watch.offered(result) {
					// The offer an earlier wake reported, while the session still holds what it held then: it
					// does not end the wait again, and prints when something else wakes it.
					done = false
				}
				switch {
				case done:
					if werr != nil {
						fmt.Fprintf(os.Stderr, "rearm agent wait: --watch could not read the board with the offer: %v\n", werr)
						watch.offered(nil)
					}
					result = watchObject(result)
				case werr != nil:
					err = werr
				default:
					done = woke
					if woke {
						result = watchObject(result)
					}
				}
			}
		}
		if err != nil {
			failures++
			if failures >= maxFailures {
				fmt.Fprintf(os.Stderr, "rearm agent wait: %d polls in a row failed: %v\n", failures, err)
				return waitExitError
			}
			fmt.Fprintf(os.Stderr, "rearm agent wait: poll failed (%d of %d in a row), retrying: %v\n", failures, maxFailures, err)
		} else {
			failures = 0
			if done {
				if watch != nil {
					watch.persist()
				}
				emitTo(out, result)
				return waitExitWork
			}
		}
		if o.timeout > 0 && !clk.now().Add(o.interval).Before(deadline) {
			timeout := map[string]interface{}{"timeout": true}
			if coord != nil {
				// What was read before the timeout, and where the next run reads on from.
				for k, v := range coord.cursorOut() {
					timeout[k] = v
				}
			}
			if watch == nil {
				// The tasks the same-agent rule keeps from the session, when the latest answer named any.
				notice.addTo(timeout)
			}
			if watch != nil {
				// The timeout keeps the state and prints the watch object too (task RD4-16).
				watch.persist()
				timeout = watchObject(nil)
				timeout["timeout"] = true
			}
			emitTo(out, timeout)
			return waitExitTimeout
		}
		clk.sleep(o.interval)
	}
}

func emitTo(out io.Writer, v interface{}) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Fprintln(out, string(b))
}

// A trigger is one thing the coordinator should look at: a task in a state that waits on it, or
// an ALERT event.
type waitTrigger struct {
	Task  string `json:"task,omitempty"`
	Kind  string `json:"kind"`
	Alert int64  `json:"alert,omitempty"`
	// New marks a trigger the last poll did not see: what woke the wait (task RD3-15). An ALERT is always new.
	New bool `json:"new,omitempty"`
}

func (t waitTrigger) id() string {
	if t.Alert != 0 {
		return fmt.Sprintf("ALERT %d", t.Alert)
	}
	return t.Task + " " + t.Kind
}

// coordinatorWait is the coordinator's loop state: the event cursor (a seq once one is known, the
// instant to read from before), the events and ALERTs seen in this run, and who merges, read once.
type coordinatorWait struct {
	opts   waitOpts
	after  *int64
	since  string
	events []map[string]interface{}
	alerts []int64
	merge  *string
	// dropped counts the oldest events let go past waitKeptEventsMax.
	dropped int
}

// cursorOut is what every exit prints about the events: those read in this run (INFO and ALERT),
// nextAfter when a seq is known, and else the instant the next run reads from. The same cursor is
// kept in --state, so a run started without --after reads on from here.
func (w *coordinatorWait) cursorOut() map[string]interface{} {
	events := w.events
	if events == nil {
		events = []map[string]interface{}{}
	}
	out := map[string]interface{}{"events": events, "nextAfter": nil}
	if w.dropped > 0 {
		out["eventsDropped"] = w.dropped
	}
	if w.after != nil {
		out["nextAfter"] = *w.after
	} else {
		out["since"] = w.since
	}
	return out
}

// poll reads the board once: the events since the cursor, the snapshot, and the seat's touch.
// It says done when a task trigger appears that the last poll did not see, or on an ALERT (task RD3-15): a set
// that only shrinks, or stays the same, is quiet.
func (w *coordinatorWait) poll(c waitClient) (bool, interface{}, error) {
	if err := c.touch(w.opts.session); err != nil {
		return false, nil, err
	}
	if err := w.readEvents(c); err != nil {
		return false, nil, err
	}
	tasks, err := c.snapshot(w.opts.board)
	if err != nil {
		return false, nil, err
	}
	triggers := taskTriggers(tasks)
	if anyDelivering(tasks) {
		if w.merge == nil {
			by, err := c.mergeBy(w.opts.board)
			if err != nil {
				return false, nil, err
			}
			w.merge = &by
		}
		if *w.merge == "COORDINATOR" {
			delivering, err := c.delivering(w.opts.board)
			if err != nil {
				return false, nil, err
			}
			triggers = append(triggers, deliveryTriggers(delivering)...)
		}
	}
	// The dedupe compares the task triggers only: an ALERT is new each time and wakes on its own, and
	// keeping it in the set would make the next run wake again on the tasks alone once it drops out.
	sort.Slice(triggers, func(i, j int) bool { return triggers[i].id() < triggers[j].id() })
	ids := make([]string, 0, len(triggers))
	for _, t := range triggers {
		ids = append(ids, t.id())
	}
	st := readWaitState(w.opts.statePath)
	fresh := newSince(ids, st.Triggers)
	for i := range triggers {
		triggers[i].New = fresh[triggers[i].id()]
	}
	for _, seq := range w.alerts {
		triggers = append(triggers, waitTrigger{Kind: "ALERT", Alert: seq, New: true})
	}
	// What woke it first, then what still waits.
	sort.Slice(triggers, func(i, j int) bool {
		if triggers[i].New != triggers[j].New {
			return triggers[i].New
		}
		return triggers[i].id() < triggers[j].id()
	})
	// The cursor is kept every poll, so a run that ends -- woken, timed out or killed -- hands the
	// next one the place it stopped reading.
	st.After, st.Since = w.after, ""
	if w.after == nil {
		st.Since = w.since
	}
	if len(w.alerts) == 0 && len(ids) == 0 {
		// An emptied set clears the triggers, so the same ones coming back later wake it again.
		st.Triggers = nil
		writeWaitState(w.opts.statePath, st)
		return false, nil, nil
	}
	// The set kept is the current one, every poll, woken or not: a trigger that leaves and comes back is
	// new again when it returns, and one already reported stays reported while it waits.
	st.Triggers = ids
	writeWaitState(w.opts.statePath, st)
	if len(w.alerts) == 0 && len(fresh) == 0 {
		return false, nil, nil
	}
	result := w.cursorOut()
	result["triggers"] = triggers
	return true, result, nil
}

// readEvents reads on from the cursor to the end, keeping INFO and ALERT events for the output and
// the ALERTs as triggers.
func (w *coordinatorWait) readEvents(c waitClient) error {
	kept, err := readBoardEvents(c, w.opts.board, &w.after, &w.since, func(kind string) bool {
		return kind == "INFO" || kind == "ALERT"
	})
	for _, e := range kept {
		w.events = append(w.events, e)
		if kind, _ := e["kind"].(string); kind == "ALERT" {
			if s, ok := e["seq"].(float64); ok {
				w.alerts = append(w.alerts, int64(s))
			}
		}
	}
	if n := len(w.events) - waitKeptEventsMax; n > 0 {
		w.dropped += n
		w.events = append([]map[string]interface{}(nil), w.events[n:]...)
	}
	return err
}

// readBoardEvents reads a board's events on from the cursor (a seq once one is known, the instant
// before) to the end, moves the cursor, and returns the events of the kinds keep takes.
func readBoardEvents(c waitClient, board string, after **int64, since *string,
	keep func(kind string) bool) ([]map[string]interface{}, error) {
	var kept []map[string]interface{}
	for {
		from := ""
		if *after == nil {
			from = *since
		}
		p, err := c.events(board, *after, from)
		if err != nil {
			return kept, err
		}
		for _, e := range p.Events {
			if kind, _ := e["kind"].(string); keep(kind) {
				kept = append(kept, e)
			}
		}
		if p.NextAfter != nil {
			a := *p.NextAfter
			*after = &a
			*since = ""
		}
		if !p.HasMore {
			return kept, nil
		}
	}
}

// taskTriggers are the snapshot's tasks that wait on the coordinator: new intake, a hop handed
// back, and a hold at the coordinator's level. A hold at the operator's level or a human gate
// waits on a person and is not one.
func taskTriggers(tasks []map[string]interface{}) []waitTrigger {
	var out []waitTrigger
	for _, entry := range tasks {
		t, _ := entry["task"].(map[string]interface{})
		if t == nil {
			continue
		}
		status, _ := t["status"].(string)
		switch status {
		case "PENDING_INTAKE", "AWAITING_COORDINATOR":
			out = append(out, waitTrigger{Task: taskName(t), Kind: status})
		case "ON_HOLD":
			h, _ := t["hold"].(map[string]interface{})
			if level, _ := h["level"].(string); level == "COORDINATOR" {
				out = append(out, waitTrigger{Task: taskName(t), Kind: "COORDINATOR_HOLD"})
			}
		}
	}
	return out
}

func anyDelivering(tasks []map[string]interface{}) bool {
	for _, entry := range tasks {
		if t, _ := entry["task"].(map[string]interface{}); t != nil {
			if s, _ := t["status"].(string); s == "DELIVERING" {
				return true
			}
		}
	}
	return false
}

// deliveryTriggers are the DELIVERING tasks with a PR not yet merged, when the merge is the
// coordinator's.
func deliveryTriggers(tasks []map[string]interface{}) []waitTrigger {
	var out []waitTrigger
	for _, t := range tasks {
		prs, _ := t["pullRequests"].([]interface{})
		for _, p := range prs {
			pr, _ := p.(map[string]interface{})
			if state, _ := pr["state"].(string); state != "MERGED" {
				out = append(out, waitTrigger{Task: taskName(t), Kind: "DELIVERING"})
				break
			}
		}
	}
	return out
}

// taskName is how a trigger names a task: its key, else its uuid.
func taskName(t map[string]interface{}) string {
	if k, _ := t["key"].(string); k != "" {
		return k
	}
	u, _ := t["uuid"].(string)
	return u
}

// newSince is the ids in the current set that the last poll's set did not hold.
func newSince(ids, last []string) map[string]bool {
	seen := map[string]bool{}
	for _, id := range last {
		seen[id] = true
	}
	out := map[string]bool{}
	for _, id := range ids {
		if !seen[id] {
			out[id] = true
		}
	}
	return out
}

// waitKept is what a coordinator's wait keeps between runs: the trigger set the last poll saw, and
// the event cursor -- a seq once one is known, else the instant to read from.
type waitKept struct {
	Triggers []string `json:"triggers,omitempty"`
	After    *int64   `json:"after,omitempty"`
	Since    string   `json:"since,omitempty"`
}

// readWaitState is the kept state; empty when the file is absent or unreadable.
func readWaitState(path string) waitKept {
	var s waitKept
	if path == "" {
		return s
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	if json.Unmarshal(b, &s) != nil {
		return waitKept{}
	}
	return s
}

func writeWaitState(path string, s waitKept) {
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	b, _ := json.Marshal(s)
	_ = os.WriteFile(path, b, 0o600)
}

// cliWaitClient reads the board with the CLI's operations and credentials. prompt is the worker's
// --prompt-version and --full-prompt (task TPF-110); nothing is remembered on the client.
type cliWaitClient struct {
	prompt promptFlags
}

func (c cliWaitClient) next(session, board string, roles []string) (interface{}, error) {
	vars := map[string]interface{}{"sessionUuid": session}
	if board != "" {
		vars["boardUuid"] = board
	}
	if len(roles) > 0 {
		vars["roles"] = roles
	}
	return nextOffer(vars, c.prompt)
}

func (cliWaitClient) events(board string, after *int64, since string) (eventPage, error) {
	vars := map[string]interface{}{"boardUuid": board}
	if after != nil {
		vars["after"] = *after
	} else if since != "" {
		vars["since"] = since
	}
	data, err := sendGraphQLRequest(rearm.AgentBoardEventsProgrammatic_Operation, vars)
	if err != nil {
		return eventPage{}, err
	}
	return pageOf(data)
}

func (cliWaitClient) snapshot(board string) ([]map[string]interface{}, error) {
	data, err := sendGraphQLRequest(rearm.AgentBoardSnapshotProgrammatic_Operation,
		map[string]interface{}{"boardUuid": board})
	if err != nil {
		return nil, err
	}
	snap, _ := data["agentBoardSnapshotProgrammatic"].(map[string]interface{})
	return mapsOf(snap["tasks"]), nil
}

func (cliWaitClient) touch(session string) error {
	_, err := sendGraphQLRequest(rearm.SessionTouchProgrammatic_Operation, map[string]interface{}{"sessionUuid": session})
	return err
}

func (cliWaitClient) mergeBy(board string) (string, error) {
	data, err := sendGraphQLRequest(rearm.AgentBoardProgrammatic_Operation, map[string]interface{}{"boardUuid": board})
	if err != nil {
		return "", err
	}
	b, _ := data["agentBoardProgrammatic"].(map[string]interface{})
	p, _ := b["effectiveDeliveryPolicy"].(map[string]interface{})
	m, _ := p["merge"].(map[string]interface{})
	by, _ := m["by"].(string)
	return by, nil
}

func (cliWaitClient) delivering(board string) ([]map[string]interface{}, error) {
	data, err := sendGraphQLRequest(rearm.AgentWaitDeliveringProgrammatic_Operation,
		map[string]interface{}{"boardUuid": board})
	if err != nil {
		return nil, err
	}
	return mapsOf(data["agentTasksProgrammatic"]), nil
}

func mapsOf(v interface{}) []map[string]interface{} {
	list, _ := v.([]interface{})
	out := make([]map[string]interface{}, 0, len(list))
	for _, e := range list {
		if m, ok := e.(map[string]interface{}); ok {
			out = append(out, m)
		}
	}
	return out
}

var agentWaitCmd = &cobra.Command{
	Use:   "wait",
	Short: "Wait for work in the background: exits 0 with the work, 2 on the timeout, 1 on repeated errors",
	Long: `Waits for work without spending an agent's turns: run it in the background and take a
turn when it exits.

A worker (the default) polls 'task next' for the session every --interval seconds and exits 0
printing the offer, the same JSON 'task next' prints. It does not claim: assign the task as usual.

A coordinator (--coordinator, with the seat's session and --board) reads the board's events, its
snapshot, and touches the seat, every interval. It exits 0 when something waits on it: a task in
PENDING_INTAKE or AWAITING_COORDINATOR, a hold at the coordinator's level, a DELIVERING task with a
PR not merged when the board's merge is the coordinator's, or an ALERT. The design checkpoint is one
such ALERT: a task whose design is reviewed stops at the coordinator before the role that carries
coordinatorCheckpoint, and the ALERT names the design rounds and the architect's note; send it on
with 'task authorize <key> --role <role>' or split it with 'task split'. A checkpoint the architect
waived with --no-split posts an INFO instead of the ALERT, printed with the events and waking
nothing: the task is queued for that role, and task list --changed-since shows it. A split request
is another: a role returned the task with --reason SPLIT and the ALERT names its proposed children;
split it with
'task split <key> --from-request' or send it on with 'task authorize <key> --role <role> --note
<why>'. It prints the triggers, the INFO and ALERT events it read, and nextAfter. It wakes when a
trigger appears that it has not
reported (a new task, or a task in a new state), or on an ALERT; a set that only shrinks stays
quiet. The set each poll saw is kept in --state, so a trigger that leaves and comes back wakes it
again. The triggers print with the new ones first, marked "new": true. A task waiting on a person
(an operator-level hold, a human gate) does not wake it.

The event cursor is kept in --state too: a wait started without --after reads on from where the
last one stopped, so what was posted while you worked your turn is read. Pass --after <nextAfter>
when the last exit printed one; nothing is lost when it printed null. The timeout prints the events
it read and the cursor as well.

--interval is 30 s or more (default 60): every agent on a host shares a limit of about 50 commands
per 30 s. --timeout (default 4h) exits 2 with {"timeout": true}: re-arm. --timeout 0 never times
out, so the wait ends only with work or with repeated errors: an agent harness that wakes the model
on every exit then wakes it only when there is something to do, instead of once per timeout to
re-arm. A failed poll is retried at the next interval; --max-failures failed polls in a row
(default 2) exit 1 with the error. A long-running wait (--timeout 0) takes a higher value, e.g. 10,
so a short outage or a token refresh race does not wake the agent. Every retried failure is logged
to stderr. A coordinator's run keeps the newest 200 events it read to print and counts the rest as
eventsDropped (they stay in 'rearm agent board events'); a --watch run reads the session's tasks and
roles again every hour. Never run it with shell tracing: credentials are in the environment.

A worker with --watch (and --board) also wakes, when no offer is there, on what happens to its
work (task RD4-3): a task the session signed off on that a later hop REJECTED, returned, or that
was reopened, or that a later hop passed after the session's own rejection (the producer's next
round landed); an open question on the board addressed to the session's role (--role, else the
roles it worked) while it is still the session's to answer: its task is not COMPLETED or CANCELLED,
and the session has published no round of the answering role's specification on it since the
question was asked (task RD4-14); an ALERT, PAUSED or RESUMED event. It prints {"offer": null, "changes": [...],
"questions": [...], "events": [...], "nextAfter": N}: each change names the task, the transition
(from, to, trigger, by, at) and the document rounds published since the session's last sign-off
on it, so the rejection can be read without a 'task show'. from and to are read from the task's
status history, never from the task's current status, which prints as "status" (task RD5-7): from
is the status the hop end's own row left, and to is where that transaction left the task, the row's
to followed through the routing rows the system wrote with it. A rejection prints from ASSIGNED, to
QUEUED; one the board parks, to ON_HOLD; a sign-off that waits on the coordinator, to
AWAITING_COORDINATOR. A rejected task the coder picked up again prints from ASSIGNED, to QUEUED,
status ASSIGNED. Every change prints "new": true or false; false marks a standing change, one an
earlier wake reported, printed again because it still stands. A wake's reason is, in that order of
reading: the offer, a change marked new, a question marked new, an event. It wakes only on what it
has not reported: the changes and questions each poll saw, and the event cursor, are kept in --state
(default ~/.rearm/wait-<board>-watch-<session>.json); a first run, with no state file, lists a
question asked before the session's last sign-off on its task without waking on it. A question
names its roles (askingRole, answeringRole), with the role config uuids beside them
(askingRoleUuid, answeringRoleUuid). An offer still wins, and with --watch it prints inside the
same object, as "offer", with the changes and questions read with it (task RD4-16): whatever ends
the wait (an offer, a change, a question, an event or the timeout), the output is that object, and
what it reported is kept in --state first, so the next run does not report it again. The timeout
prints the object with "timeout": true. A watch makes two more reads a poll (the snapshot and the
events), an offer's poll included.

A watch wakes only on what is the session's (task t20261217-063836-18973). --changes own (the
default) lists and wakes on a change only when the task now sits with one of the session's roles
(its role is one of them, queued, or held by the session itself: one another session holds is that
session's work), or when it is parked (not QUEUED or ASSIGNED, e.g. AWAITING_COORDINATOR or
ON_HOLD) after a hop rejected or returned the session's own output: the session's pass is the
newest hop end or reopen before it, printed as "yourOutput": true. A rejection that sent the task
to another role is not listed, and stays unreported: when the task later comes to one of the
session's roles, it wakes then. --changes all lists and wakes on every change described above, as
before; --changes none on none. A question wakes only the session that answers it: the one the
snapshot says holds the task; else, when a session holds it as the answering role, that one; else
the newest to sign off on the task as the answering role, while that session is open. When no
session of that role ever signed off on it, or the newest one is closed (or its status cannot be
read), every session of the role wakes, as before. A run takes a "not the session's" decision again
when the task's holder changes, or an hour after it made it. An offer the session was already woken
on (the same task, offered for the same role, with the same newest status-history row) does not end
the wait again within --repeat-offer-after (default 30m) of that wake, while the session still
holds every task it held then, and it held at least one: it started on the offer and its hop has
not assigned it yet. A session that held nothing had nothing keeping it from the offer, so a repeat
(its take failed, or it restarted) wakes it. A re-queue or a new round writes a new row and wakes
at once; a task the session held that left it (one of its hops ended, so a session that put the
offer off for want of a free hop can take it now) wakes it on the repeat; and past the window the
standing offer wakes once more. A repeat that did not wake still prints, as "offer" with
"offerRepeat": true, when something else wakes the session. --repeat-offer-after 0 wakes on every
poll that brings an offer. ALERT, PAUSED and RESUMED still wake every worker: a board event names
no task and no role.

A worker's poll that brings no offer also asks, at the first such poll and then at most every 5
minutes, which queued tasks its roles would be offered but for the same-agent rule: the agent of a
task's last sign-off does not take a role that requires a distinct agent (task TPF-390). A task it
has not been told of prints one line on stderr, "rearm: " and the server's sentence, once: what it
was told is kept in the session's local state, and told again only when the task's last sign-off
changes. This never ends the wait; the seat has nothing to do but go on waiting, and the
coordinator is alerted. The timeout object then carries "barred": the latest answer's entries, each
as served plus "new" (whether this run told it); with nothing barred it is {"timeout": true} as
before. With --watch the object carries "barred" whenever the latest answer was not empty. A
coordinator never asks. A server without the query, or a failure of it, fails no poll.

` + promptByVersionHelp + `
--prompt-version and --full-prompt are for a worker; --coordinator reads no prompt
and ignores them.`,
	Run: func(cmd *cobra.Command, args []string) {
		// a failed poll is repeated at the next interval; set before boardArg, which can be the first call
		repeatsFailedCalls = true
		if traced(os.Getenv("SHELLOPTS")) {
			fmt.Fprintln(os.Stderr, "do not trace this command: credentials are in the environment")
			os.Exit(waitExitError)
		}
		roles := cleanRoles(waitRoles)
		if cmd.Flags().Changed("role") && len(roles) == 0 {
			fmt.Fprintln(os.Stderr, "rearm: --role was given but is empty; name a role, or leave --role out to consider every role")
			os.Exit(waitExitError)
		}
		if strings.TrimSpace(waitBoard) != "" {
			waitBoard = boardArg(waitBoard)
		}
		o, err := waitOptsOf(waitSession, waitBoard, roles, waitCoordinator, waitAfter, waitInterval, waitTimeout, waitState)
		if err == nil {
			o, err = o.failingAfter(waitMaxFailures)
		}
		if err == nil && !waitWatch && (cmd.Flags().Changed("changes") || cmd.Flags().Changed("repeat-offer-after")) {
			err = fmt.Errorf("--changes and --repeat-offer-after are for --watch")
		}
		if err == nil && waitWatch {
			o.changes, err = watchChangesOf(waitChanges)
			o.offerQuiet = waitOfferQuiet
			if err == nil {
				o, err = o.watching()
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(waitExitError)
		}
		requirePromptFlags(waitPromptFlags)
		os.Exit(runWait(o, cliWaitClient{prompt: waitPromptFlags}, realClock{}, os.Stdout))
	},
}

func init() {
	agentWaitCmd.Flags().StringVar(&waitSession, "session", "", "the session waiting: a worker's, or the coordinator seat's — required")
	agentWaitCmd.Flags().StringVar(&waitBoard, "board", "", "the board; required with --coordinator")
	agentWaitCmd.Flags().StringSliceVar(&waitRoles, "role", nil, "a worker's roles, as for 'task next' (repeat or comma-separate)")
	agentWaitCmd.Flags().BoolVar(&waitCoordinator, "coordinator", false, "wait as the board's coordinator")
	agentWaitCmd.Flags().Int64Var(&waitAfter, "after", 0, "coordinator or --watch: the event seq to read on from (default: where the last wait stopped, else now)")
	agentWaitCmd.Flags().IntVar(&waitInterval, "interval", 60, "seconds between polls, 30 or more")
	agentWaitCmd.Flags().DurationVar(&waitTimeout, "timeout", 4*time.Hour, "exit 2 after this long with nothing to do; 0 never times out")
	agentWaitCmd.Flags().IntVar(&waitMaxFailures, "max-failures", waitMaxFailuresDefault, "failed polls in a row that exit 1; each one before is retried at the next interval")
	agentWaitCmd.Flags().StringVar(&waitState, "state", "", "coordinator or --watch: where the last poll's triggers are kept (default ~/.rearm/wait-<board>.json; with --watch wait-<board>-watch-<session>.json)")
	addPromptFlags(agentWaitCmd, &waitPromptFlags)
	agentWaitCmd.Flags().BoolVar(&waitWatch, "watch", false, "worker: also wake on a rejection, return or reopen of a task the session signed off on, the producer's next pass after its own rejection, an open question to its role, or an ALERT/PAUSED/RESUMED event; needs --board")
	agentWaitCmd.Flags().StringVar(&waitChanges, "changes", string(watchChangesOwn), "--watch: which changes wake it: own (the task now sits with one of the session's roles, or a rejection of its own output parked it), all, or none")
	agentWaitCmd.Flags().DurationVar(&waitOfferQuiet, "repeat-offer-after", 30*time.Minute, "--watch: an offer a wake already reported wakes it again only after this long, or once a task the session held then left it; a re-queue or new round wakes at once; 0 wakes on every poll")
	agentCmd.AddCommand(agentWaitCmd)
}
