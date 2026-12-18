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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A worker's wait with --watch (task RD4-3). Without it a worker wakes only on an offer, so an
// architect answering tester rejections, or a reviewer following its review items, ran a polling loop of
// its own beside the wait. With it, a poll that finds no offer also reads the board's snapshot and
// its events, and wakes on:
//   (a) a task the session signed off on that a later hop rejected, returned, or that was reopened,
//       or that a later hop passed after the session's own rejection (the producer's next round);
//   (b) an open question on the board addressed to the session's role, while it is still the
//       session's to answer (task RD4-14): its task is open and the session published no round of
//       the answering role's specification on it since it was asked;
//   (c) an ALERT, PAUSED or RESUMED event since the cursor.
// Each of them only when it is the session's (task t20261217-063836-18973). With --changes own, the
// default, a change wakes only when the task now sits with one of the session's roles, or it is parked
// (not queued or assigned) after a hop rejected or returned the session's own output. A question wakes
// only the session that answers it: the one holding the task, else the one assigned it as the answering
// role, else the newest to sign off as that role while it is open; when there is none, every session of
// the role. An offer the session was already woken on wakes it again only after --repeat-offer-after,
// or once a task it held then left it. An ALERT still wakes every worker: a board event names no task
// and no role.
// It wakes only on what it has not reported (as the coordinator's wait, task RD3-15): the changes
// and the questions each poll saw, and the event cursor, are kept in --state.
// Whatever ends the wait -- an offer, a change, a question, an event or the timeout -- the watch has read
// the board and kept what it saw before the process exits, and it prints one shape, the watch object,
// with the offer inside it or null (task RD4-16).

// What a watch reads beyond the worker's next, and only what it uses: the session's tasks and the
// board's role names once a run, and a task's hops and documents only when the snapshot shows the
// task moved.
const (
	watchScopeOp = `query AgentWaitWatchScope($sessionUuid: ID!, $boardUuid: ID!) {
	sessionProgrammatic(sessionUuid: $sessionUuid) { tasksWorked { uuid key role board } }
	agentTaskRoleConfigsProgrammatic(boardUuid: $boardUuid) { uuid name producesOutputs { specification } }
}`
	watchTasksOp = `query AgentWaitWatchTasks($taskUuids: [ID!]!) { agentTasksByUuidProgrammatic(taskUuids: $taskUuids) {
	key uuid status role
	signOffs { role session signedOffAt outcome }
	returns { role session reason returnedAt }
	reopens { role at reason by { kind name } }
	assignment { session role }
	statusHistory { from to at trigger actor { kind } }
	documents { uuid createdDate document { specification path round advisory publishedByRole session reviewItems { verdict } } }
} }`
	watchSessionOp = `query AgentWaitWatchSession($sessionUuid: ID!) { sessionProgrammatic(sessionUuid: $sessionUuid) { uuid status } }`
	// watchSessionOpen is the status of a session that can still answer.
	watchSessionOpen = "OPEN"
	// watchStatusQueued and watchStatusAssigned are the task statuses in which a task sits with its role.
	watchStatusQueued   = "QUEUED"
	watchStatusAssigned = "ASSIGNED"
	// watchActorSession is the actor kind of a session, as a snapshot's holder names it.
	watchActorSession = "SESSION"
	// watchTasksPage is the most tasks one AgentTasksByUuid read takes.
	watchTasksPage = 100
	// watchRescopeEvery is how often a watch reads the session's tasks and the board's roles again.
	watchRescopeEvery = time.Hour
)

// watchReader is what a watch reads besides the board a worker's and a coordinator's wait read.
type watchReader interface {
	// scope is the tasks the session worked (Session.tasksWorked) and the board's roles: uuid, name and
	// the specifications each produces.
	scope(session, board string) (worked, roles []map[string]interface{}, err error)
	// tasks is the named tasks with their hops, status history and documents.
	tasks(uuids []string) ([]map[string]interface{}, error)
	// sessionOpen says whether a session is open: one that is closed answers no question.
	sessionOpen(session string) (bool, error)
}

// watching checks and completes the options of a worker's --watch.
func (o waitOpts) watching() (waitOpts, error) {
	if o.coordinator {
		return o, fmt.Errorf("--watch is a worker's; a coordinator's wait already wakes on the board")
	}
	if strings.TrimSpace(o.board) == "" {
		return o, fmt.Errorf("--watch needs --board: the board whose tasks and events to watch")
	}
	if o.statePath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return o, fmt.Errorf("no home directory for the state file; pass --state: %v", err)
		}
		o.statePath = filepath.Join(home, ".rearm", "wait-"+o.board+"-watch-"+o.session+".json")
	}
	if o.changes == "" {
		o.changes = watchChangesOwn
	}
	if o.offerQuiet < 0 {
		return o, fmt.Errorf("--repeat-offer-after is 0 or positive, e.g. 30m")
	}
	o.watch = true
	return o, nil
}

// watchChanges is which changes a watch wakes on (--changes).
type watchChanges string

const (
	// watchChangesOwn: a change whose task now sits with one of the session's roles, or whose hop took the
	// session's own output.
	watchChangesOwn watchChanges = "own"
	// watchChangesAll: every change on a task the session signed off on, as before --changes.
	watchChangesAll watchChanges = "all"
	// watchChangesNone: no change; the session learns of its work from offers alone.
	watchChangesNone watchChanges = "none"
)

// watchChangesOf reads --changes.
func watchChangesOf(v string) (watchChanges, error) {
	switch c := watchChanges(strings.ToLower(strings.TrimSpace(v))); c {
	case watchChangesOwn, watchChangesAll, watchChangesNone:
		return c, nil
	}
	return "", fmt.Errorf("--changes is own, all or none, not %q", v)
}

// watchChange is what happened to a task the session signed off on, as a wake prints it. From and To
// are one transition, the one the change wrote in the task's status history; Status is where the task
// stands at the poll, which a later hop (a pick-up) may have moved on (task RD5-7).
type watchChange struct {
	Task    string `json:"task"`
	Uuid    string `json:"uuid"`
	From    string `json:"from,omitempty"`
	To      string `json:"to"`
	Status  string `json:"status"`
	Role    string `json:"role,omitempty"`
	Trigger string `json:"trigger"`
	// By is the role whose hop rejected, returned or passed it, or who reopened it.
	By string `json:"by,omitempty"`
	// YourOutput says the hop that rejected or returned it took the session's own output: the session's
	// sign-off is the newest hop end before it.
	YourOutput bool   `json:"yourOutput,omitempty"`
	At         string `json:"at"`
	Reason     string `json:"reason,omitempty"`
	// Documents are the rounds published on the task since the session's last sign-off on it, oldest first.
	Documents []watchDocument `json:"documents"`
	// New is always printed: false marks a standing change, one an earlier wake reported (task RD5-7).
	New bool `json:"new"`
}

// id names the change, not the task's state: the same rejection read again is not new, a second one is.
func (c watchChange) id() string { return c.Uuid + " " + c.Trigger + " " + c.At }

type watchDocument struct {
	Release       string      `json:"release"`
	Specification string      `json:"specification,omitempty"`
	Round         interface{} `json:"round,omitempty"`
	Path          string      `json:"path,omitempty"`
	Advisory      bool        `json:"advisory,omitempty"`
	Role          string      `json:"publishedByRole,omitempty"`
	Verdict       string      `json:"verdict,omitempty"`
	PublishedAt   string      `json:"publishedAt,omitempty"`
}

// watchQuestion is an open question on the board addressed to the session's role. The roles print by
// name, with the role config uuids beside them for scripts (task RD4-14).
type watchQuestion struct {
	Task              string `json:"task"`
	AskingRole        string `json:"askingRole,omitempty"`
	AskingRoleUuid    string `json:"askingRoleUuid,omitempty"`
	AnsweringRole     string `json:"answeringRole"`
	AnsweringRoleUuid string `json:"answeringRoleUuid"`
	QuestionsRelease  string `json:"questionsRelease"`
	AskedAt           string `json:"askedAt,omitempty"`
	New               bool   `json:"new,omitempty"`
	taskUuid          string
	// holder is the session the snapshot says holds the task, or "".
	holder string
}

func (q watchQuestion) id() string { return q.Task + " " + q.QuestionsRelease }

// watchKept is what a watch keeps between polls and runs: per task the snapshot's fingerprint and the
// change it stands at, the questions the last poll saw, and the event cursor.
type watchKept struct {
	Tasks     map[string]watchTaskKept `json:"tasks,omitempty"`
	Questions []string                 `json:"questions,omitempty"`
	After     *int64                   `json:"after,omitempty"`
	Since     string                   `json:"since,omitempty"`
	// Offer is the last offer a wake reported, so the same offer does not wake the session again at once.
	Offer *watchOfferKept `json:"offer,omitempty"`
}

// watchOfferKept is an offer a wake reported: what names it (offerId), when it was reported, and the
// tasks the session held then (the snapshot's holder).
type watchOfferKept struct {
	Id   string   `json:"id"`
	At   string   `json:"at"`
	Held []string `json:"held,omitempty"`
}

type watchTaskKept struct {
	// Seen is the task in the last poll's snapshot: its status, role and latest document releases. A
	// task that did not move is not read again.
	Seen   string       `json:"seen"`
	Change *watchChange `json:"change,omitempty"`
	// Reported is the id of the change a wake last reported on the task, "" for none. A state written
	// before it existed has none: its Change is the one reported.
	Reported *string `json:"reported,omitempty"`
	// Mine is what the session itself did on the task, read with the change. A state written before it
	// existed has none, so the task is read again once.
	Mine *watchMine `json:"mine,omitempty"`
}

// watchMine is the session's own record on a task: its last sign-off, and per specification the newest
// round it published. A question is the session's while neither answers it (task RD4-14).
type watchMine struct {
	SignedOff string            `json:"signedOff,omitempty"`
	Rounds    map[string]string `json:"rounds,omitempty"`
}

// workerWatch is a watch's loop state: the event cursor, the watched events read in this run, and the
// session's tasks and roles, read once a run (they change only when the session takes a task, after
// the wait has exited).
type workerWatch struct {
	opts   waitOpts
	after  *int64
	since  string
	events []map[string]interface{}
	worked []map[string]interface{}
	roles  map[string]bool
	// names and answers are the board's roles by uuid: the name, and the specifications it produces.
	names   map[string]string
	answers map[string][]string
	scoped  bool
	// scopedAt is when the tasks and roles were read: a run with no deadline reads them again every
	// watchRescopeEvery, as the re-arm of a run with one did, so a role taken during the wait is watched.
	scopedAt time.Time
	clk      waitClock
	// changes and questions are what the last poll that read the whole board saw, new ones first; polled
	// says one has, so the state holds the sets this run printed (task RD4-16).
	changes   []watchChange
	questions []watchQuestion
	polled    bool
	// roleNames is the session's roles by name, in lower case, as a task's role and a sign-off's name them.
	roleNames map[string]bool
	// answerer is, per question this run decided on, whether the session is the one to answer it.
	answerer map[string]watchAnswer
	// offer is the offer this run reports, kept in the state on exit; repeat says an earlier wake already
	// reported it and it did not wake this one.
	offer  *watchOfferKept
	repeat bool
	// held is the tasks the last poll's snapshot shows the session holding.
	held []string
}

func newWorkerWatch(o waitOpts, clk waitClock) *workerWatch {
	w := &workerWatch{opts: o, clk: clk, answerer: map[string]watchAnswer{}}
	// The cursor starts as the coordinator's does: --after, else where the last run stopped, else now.
	st := readWatchState(o.statePath)
	switch {
	case o.after > 0:
		a := o.after
		w.after = &a
	case st.After != nil:
		w.after = st.After
	case st.Since != "":
		w.since = st.Since
	default:
		w.since = clk.now().UTC().Format(time.RFC3339)
	}
	return w
}

// cursorOut is where the next run reads the events on from: nextAfter once a seq is known, else the
// instant.
func (w *workerWatch) cursorOut() map[string]interface{} {
	out := map[string]interface{}{"nextAfter": nil}
	if w.after != nil {
		out["nextAfter"] = *w.after
	} else {
		out["since"] = w.since
	}
	return out
}

func watchedEventKind(kind string) bool {
	return kind == "ALERT" || kind == "PAUSED" || kind == "RESUMED"
}

// object is what a watch prints on every exit (task RD4-16): the offer or null, the changes and the
// questions the last poll saw (new ones first, marked new), the watched events read in this run, and
// the cursor. A caller parses one shape whatever ended the wait.
func (w *workerWatch) object(offer interface{}) map[string]interface{} {
	out := w.cursorOut()
	out["offer"] = offer
	if offer != nil && w.repeat {
		out["offerRepeat"] = true
	}
	changes, questions, events := w.changes, w.questions, w.events
	if changes == nil {
		changes = []watchChange{}
	}
	if questions == nil {
		questions = []watchQuestion{}
	}
	if events == nil {
		events = []map[string]interface{}{}
	}
	out["changes"] = changes
	out["questions"] = questions
	out["events"] = events
	return out
}

// persist writes the event cursor to the state before the process exits (task RD4-16). The sets are
// written by every poll that reads the whole board; this keeps the cursor of the events printed on an
// exit whose last read stopped short. With no state file and no whole poll in this run it writes
// nothing, so the next run keeps the first-run baseline (task RD4-14).
func (w *workerWatch) persist() {
	if !w.polled && !watchStateExists(w.opts.statePath) {
		return
	}
	st := readWatchState(w.opts.statePath)
	st.After, st.Since = w.after, ""
	if w.after == nil {
		st.Since = w.since
	}
	if w.offer != nil && !w.repeat {
		st.Offer = w.offer
	}
	writeWatchState(w.opts.statePath, st)
}

// offered takes the offer a poll brought, after the poll read the snapshot, and says whether it ends the
// wait: not when it is the offer an earlier wake reported, within --repeat-offer-after of that wake, while
// the session still holds every task it held then. The same offer is the same task, offered for the same
// role, with the same newest status-history row: a re-queue or a new round writes a row and wakes again.
// A task the session held that left it (a hop of the session ended) wakes it on the repeat too: a session
// that put the offer off for want of a free hop takes it then. A repeat that does not wake still prints,
// marked offerRepeat, when something else wakes the session. nil forgets the poll's offer.
func (w *workerWatch) offered(offer interface{}) bool {
	w.offer, w.repeat = nil, false
	id := offerId(offer)
	if id == "" {
		return true
	}
	now := w.clk.now()
	w.offer = &watchOfferKept{Id: id, At: now.UTC().Format(time.RFC3339Nano), Held: w.held}
	if w.opts.offerQuiet <= 0 {
		return true
	}
	last := readWatchState(w.opts.statePath).Offer
	if last == nil || last.Id != id || !now.Before(timeOf(last.At).Add(w.opts.offerQuiet)) {
		return true
	}
	if len(last.Held) == 0 {
		// The session held nothing when it was woken: nothing kept it from taking the offer, so a repeat
		// means the take failed or the session restarted, and it wakes again.
		return true
	}
	for _, u := range last.Held {
		if !contains(w.held, u) {
			return true
		}
	}
	w.repeat = true
	return false
}

// offerId names an offer: its task, the role it is offered for, and the task's newest status-history
// row; "" when the offer has no task uuid.
func offerId(offer interface{}) string {
	o, _ := offer.(map[string]interface{})
	t, _ := o["task"].(map[string]interface{})
	u := str(t["uuid"])
	if u == "" {
		return ""
	}
	row := ""
	var newest time.Time
	for _, h := range mapsOf(t["statusHistory"]) {
		if at := timeOf(h["at"]); row == "" || !at.Before(newest) {
			newest = at
			row = str(h["at"]) + " " + str(h["trigger"]) + " " + str(h["to"])
		}
	}
	return u + " " + str(o["role"]) + " " + row
}

// poll reads the board once and says woke when something it has not reported appeared: a change on a
// task the session signed off on, a question to its role, or a watched event. It runs after every next
// that did not fail, an offer included, so the state holds what the exit prints (task RD4-16).
func (w *workerWatch) poll(c waitClient) (bool, error) {
	r, ok := c.(watchReader)
	if !ok {
		return false, fmt.Errorf("--watch: this client cannot read the session's tasks")
	}
	if !w.scoped || !w.clk.now().Before(w.scopedAt.Add(watchRescopeEvery)) {
		worked, roles, err := r.scope(w.opts.session, w.opts.board)
		if err != nil {
			return false, err
		}
		w.worked, w.roles = watchScope(w.opts, worked, roles)
		w.names, w.answers = roleFacts(roles)
		w.roleNames = map[string]bool{}
		for u := range w.roles {
			w.roleNames[strings.ToLower(w.names[u])] = true
		}
		w.scoped, w.scopedAt = true, w.clk.now()
	}
	events, err := readBoardEvents(c, w.opts.board, &w.after, &w.since, watchedEventKind)
	w.events = append(w.events, events...)
	if err != nil {
		return false, err
	}
	snap, err := c.snapshot(w.opts.board)
	if err != nil {
		return false, err
	}
	byUuid := map[string]map[string]interface{}{}
	w.held = nil
	for _, e := range snap {
		if t, _ := e["task"].(map[string]interface{}); t != nil {
			u, _ := t["uuid"].(string)
			byUuid[u] = e
			if holderOf(e) == w.opts.session {
				w.held = append(w.held, u)
			}
		}
	}
	sort.Strings(w.held)

	// A first run has no state file: its baseline is the session's own sign-offs (task RD4-14).
	first := !watchStateExists(w.opts.statePath)
	st := readWatchState(w.opts.statePath)
	kept := map[string]watchTaskKept{}
	var moved []string
	for _, t := range w.worked {
		u, _ := t["uuid"].(string)
		seen := seenOf(byUuid[u])
		last, had := st.Tasks[u]
		if !had || last.Seen != seen || last.Mine == nil {
			moved = append(moved, u)
		}
		reported := last.Reported
		if reported == nil {
			id := ""
			if last.Change != nil {
				id = last.Change.id()
			}
			reported = &id
		}
		kept[u] = watchTaskKept{Seen: seen, Change: last.Change, Mine: last.Mine, Reported: reported}
	}
	if len(moved) > 0 {
		for _, u := range moved {
			if k := kept[u]; k.Mine == nil {
				k.Mine = &watchMine{}
				kept[u] = k
			}
		}
		for i := 0; i < len(moved); i += watchTasksPage {
			end := i + watchTasksPage
			if end > len(moved) {
				end = len(moved)
			}
			details, err := r.tasks(moved[i:end])
			if err != nil {
				return false, err
			}
			for _, d := range details {
				u, _ := d["uuid"].(string)
				k := kept[u]
				k.Change = changeOf(d, w.opts.session)
				k.Mine = mineOf(d, w.opts.session)
				kept[u] = k
			}
		}
	}

	changes := []watchChange{}
	woke := len(w.events) > 0
	for _, t := range w.worked {
		u, _ := t["uuid"].(string)
		k := kept[u]
		if k.Change == nil || !w.reports(*k.Change, holderOf(byUuid[u])) {
			// A change that is not the session's is not listed, and stays unreported: should the task come
			// to one of its roles later, the same change wakes it then.
			continue
		}
		ch := *k.Change
		ch.New = *k.Reported != ch.id()
		id := ch.id()
		k.Reported = &id
		kept[u] = k
		woke = woke || ch.New
		changes = append(changes, ch)
	}
	// A question the state lists was the session's when a poll listed it: it is not read again.
	for _, id := range st.Questions {
		if _, ok := w.answerer[id]; !ok {
			w.answerer[id] = watchAnswer{mine: true}
		}
	}
	questions, err := w.answering(r, questionsTo(snap, w.roles, w.names, w.answers, kept))
	if err != nil {
		return false, err
	}
	qids := make([]string, 0, len(questions))
	for _, q := range questions {
		qids = append(qids, q.id())
	}
	fresh := newSince(qids, st.Questions)
	for i := range questions {
		q := &questions[i]
		q.New = fresh[q.id()]
		// With no state, a question asked before the session's last sign-off on its task is one the
		// session has already acted on: listed, not new.
		if first && q.New {
			if m := kept[q.taskUuid].Mine; m != nil && m.SignedOff != "" && timeOf(q.AskedAt).Before(timeOf(m.SignedOff)) {
				q.New = false
			}
		}
		woke = woke || q.New
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].New && !changes[j].New })
	sort.SliceStable(questions, func(i, j int) bool { return questions[i].New && !questions[j].New })

	// Kept every poll, woken or not: what was reported stays reported while it stands, and an emptied
	// set clears, so the same question asked again later wakes it again.
	st.Tasks, st.Questions = kept, qids
	if len(qids) == 0 {
		st.Questions = nil
	}
	st.After, st.Since = w.after, ""
	if w.after == nil {
		st.Since = w.since
	}
	writeWatchState(w.opts.statePath, st)
	w.changes, w.questions, w.polled = changes, questions, true
	return woke, nil
}

// reports says whether a change is the session's to be woken on, by --changes; holder is the session the
// snapshot says holds the task, or "".
func (w *workerWatch) reports(ch watchChange, holder string) bool {
	switch w.opts.changes {
	case watchChangesAll:
		return true
	case watchChangesNone:
		return false
	}
	if w.roleNames[strings.ToLower(ch.Role)] {
		// A task another session already holds is that session's work, even in one of this session's roles.
		return holder == "" || holder == w.opts.session
	}
	// A task queued for or assigned to a role sits with that role; one parked (AWAITING_COORDINATOR,
	// ON_HOLD) sits with nobody, and a rejection of the session's own output that parked it is the
	// session's to hear of.
	return ch.YourOutput && ch.Status != watchStatusQueued && ch.Status != watchStatusAssigned
}

// answering keeps the questions the session is the one to answer: it holds the task as the answering
// role, or, when no session of that role holds it, it is the newest to sign off on the task as that role.
// When no session ever signed off as that role, or the newest one is closed (or its status cannot be
// read), every session of the role is woken, as before. A task's hops, and the other session's status,
// are read when the question is first seen in a run, and again when a "not the session's" decision is
// stale (decided), never when the snapshot says the session holds the task.
func (w *workerWatch) answering(r watchReader, qs []watchQuestion) ([]watchQuestion, error) {
	var unread []string
	for _, q := range qs {
		if !w.decided(q) && q.holder != w.opts.session && !contains(unread, q.taskUuid) {
			unread = append(unread, q.taskUuid)
		}
	}
	details := map[string]map[string]interface{}{}
	for i := 0; i < len(unread); i += watchTasksPage {
		end := i + watchTasksPage
		if end > len(unread) {
			end = len(unread)
		}
		read, err := r.tasks(unread[i:end])
		if err != nil {
			return nil, err
		}
		for _, d := range read {
			details[str(d["uuid"])] = d
		}
	}
	out := []watchQuestion{}
	for _, q := range qs {
		mine := w.answerer[q.id()].mine
		if !w.decided(q) {
			mine = true
			if q.holder != w.opts.session {
				who, held := answererOf(details[q.taskUuid], q.AnsweringRole)
				if who != "" && who != w.opts.session {
					open := held
					if !held {
						// A failed read wakes it: a question must not go to a session that cannot answer.
						open, _ = r.sessionOpen(who)
					}
					mine = !open
				}
			}
			w.answerer[q.id()] = watchAnswer{mine: mine, holder: q.holder, at: w.clk.now()}
		}
		if mine {
			out = append(out, q)
		}
	}
	return out, nil
}

// watchAnswer is a run's decision on whether the session answers a question: the snapshot's holder of the
// task and the time it was decided on.
type watchAnswer struct {
	mine   bool
	holder string
	at     time.Time
}

// decided says whether the run's decision on the question stands. One that it is the session's stands
// while the question does; one that it is not is taken again once the task's holder changes (the session
// or another took it up) or watchRescopeEvery after it was made (the answering session may have closed).
func (w *workerWatch) decided(q watchQuestion) bool {
	a, ok := w.answerer[q.id()]
	if !ok {
		return false
	}
	if a.mine {
		return true
	}
	return q.holder != w.opts.session && a.holder == q.holder && w.clk.now().Before(a.at.Add(watchRescopeEvery))
}

// answererOf is the session to answer a question to the role on the task: the session assigned the task
// as that role (held), else the newest to sign off on it as that role; "" when the task was not read or
// no session of that role holds it or signed off on it.
func answererOf(t map[string]interface{}, role string) (string, bool) {
	if t == nil {
		return "", false
	}
	role = strings.ToLower(role)
	if a, _ := t["assignment"].(map[string]interface{}); a != nil && strings.ToLower(str(a["role"])) == role {
		return str(a["session"]), true
	}
	who := ""
	var newest time.Time
	for _, s := range mapsOf(t["signOffs"]) {
		if strings.ToLower(str(s["role"])) != role {
			continue
		}
		if at := timeOf(s["signedOffAt"]); who == "" || !at.Before(newest) {
			newest, who = at, str(s["session"])
		}
	}
	return who, false
}

// watchScope is the session's tasks on the board, and the uuids of the roles it waits as: --role
// when given (a name, in any case, or a uuid), else every role it worked a task of the board as.
func watchScope(o waitOpts, worked, roles []map[string]interface{}) ([]map[string]interface{}, map[string]bool) {
	var mine []map[string]interface{}
	names := map[string]bool{}
	for _, t := range worked {
		if b, _ := t["board"].(string); b != o.board {
			continue
		}
		mine = append(mine, t)
		if r, _ := t["role"].(string); r != "" && len(o.roles) == 0 {
			names[strings.ToLower(r)] = true
		}
	}
	for _, r := range o.roles {
		names[strings.ToLower(r)] = true
	}
	uuids := map[string]bool{}
	for _, r := range roles {
		u, _ := r["uuid"].(string)
		n, _ := r["name"].(string)
		if names[strings.ToLower(n)] || names[strings.ToLower(u)] {
			uuids[u] = true
		}
	}
	return mine, uuids
}

// seenOf is a snapshot entry as a watch compares it between polls: the task's status and role and its
// latest document releases. A hop ending moves one of them.
func seenOf(e map[string]interface{}) string {
	if e == nil {
		return "absent"
	}
	t, _ := e["task"].(map[string]interface{})
	status, _ := t["status"].(string)
	role, _ := t["role"].(string)
	var docs []string
	for _, d := range mapsOf(e["latestDocuments"]) {
		u, _ := d["uuid"].(string)
		l, _ := d["lifecycle"].(string)
		docs = append(docs, u+"@"+l)
	}
	sort.Strings(docs)
	return status + "|" + role + "|" + strings.Join(docs, ",")
}

// changeOf is where a task stands for the session: the newest hop end or reopen after the session's
// own last hop end on it, when that is a rejection, a return or a reopen, or a pass after the session's
// own rejection (the producer's next round landed); nil when it is any other pass, when nothing happened
// since, or when the session never signed off on the task.
func changeOf(t map[string]interface{}, session string) *watchChange {
	var mine time.Time
	signed, rejected := false, false
	for _, s := range mapsOf(t["signOffs"]) {
		if who, _ := s["session"].(string); who == session {
			if at := timeOf(s["signedOffAt"]); !signed || !at.Before(mine) {
				mine = at
				rejected = str(s["outcome"]) == "REJECTED"
			}
			signed = true
		}
	}
	if !signed {
		return nil
	}
	for _, r := range mapsOf(t["returns"]) {
		if who, _ := r["session"].(string); who == session {
			if at := timeOf(r["returnedAt"]); at.After(mine) {
				mine, rejected = at, false
			}
		}
	}
	type hopEnd struct {
		at      time.Time
		raw     string
		trigger string
		by      string
		reason  string
	}
	var newest *hopEnd
	consider := func(h hopEnd) {
		if !h.at.After(mine) {
			return
		}
		if newest == nil || h.at.After(newest.at) {
			newest = &h
		}
	}
	for _, s := range mapsOf(t["signOffs"]) {
		raw, _ := s["signedOffAt"].(string)
		outcome, _ := s["outcome"].(string)
		role, _ := s["role"].(string)
		trigger := "PASSED"
		if outcome == "REJECTED" {
			trigger = "REJECTED"
		}
		consider(hopEnd{at: timeOf(raw), raw: raw, trigger: trigger, by: role})
	}
	for _, r := range mapsOf(t["returns"]) {
		raw, _ := r["returnedAt"].(string)
		role, _ := r["role"].(string)
		reason, _ := r["reason"].(string)
		consider(hopEnd{at: timeOf(raw), raw: raw, trigger: "RETURNED", by: role, reason: reason})
	}
	for _, r := range mapsOf(t["reopens"]) {
		raw, _ := r["at"].(string)
		by := ""
		if a, _ := r["by"].(map[string]interface{}); a != nil {
			by, _ = a["name"].(string)
		}
		reason, _ := r["reason"].(string)
		consider(hopEnd{at: timeOf(raw), raw: raw, trigger: "REOPENED", by: by, reason: reason})
	}
	if newest == nil || (newest.trigger == "PASSED" && !rejected) {
		return nil
	}
	status, _ := t["status"].(string)
	role, _ := t["role"].(string)
	from, to := transitionOf(t, newest.trigger, newest.at)
	yours := (newest.trigger == "REJECTED" || newest.trigger == "RETURNED") && tookOutputOf(t, session, newest.at)
	return &watchChange{Task: taskName(t), Uuid: str(t["uuid"]), From: from, To: to, Status: status, Role: role, Trigger: newest.trigger, By: newest.by, YourOutput: yours,
		At: newest.raw, Reason: newest.reason, Documents: documentsSince(t, mine)}
}

// tookOutputOf says whether the newest hop end or reopen on the task before the instant is a pass by the session:
// the hop that ended at the instant worked on the session's output.
func tookOutputOf(t map[string]interface{}, session string, at time.Time) bool {
	who, passed := "", false
	var newest time.Time
	seen := false
	end := func(when time.Time, s string, pass bool) {
		if !when.Before(at) || (seen && when.Before(newest)) {
			return
		}
		newest, who, passed, seen = when, s, pass, true
	}
	for _, s := range mapsOf(t["signOffs"]) {
		end(timeOf(s["signedOffAt"]), str(s["session"]), str(s["outcome"]) != "REJECTED")
	}
	for _, r := range mapsOf(t["returns"]) {
		end(timeOf(r["returnedAt"]), str(r["session"]), false)
	}
	for _, r := range mapsOf(t["reopens"]) {
		end(timeOf(r["at"]), "", false)
	}
	return seen && passed && who == session
}

// transitionOf is the status the task left at the change and the one the change's transaction left it
// in, from its status history (task RD5-7). from is the from of the hop end's own row (hopEndRow); to
// follows that row's chain (chainedTo). Both are empty when the history has no such row.
func transitionOf(t map[string]interface{}, trigger string, at time.Time) (string, string) {
	rows := mapsOf(t["statusHistory"])
	i := hopEndRow(rows, trigger, at)
	if i < 0 {
		return "", ""
	}
	from, _ := rows[i]["from"].(string)
	return from, chainedTo(rows, i, at)
}

// hopEndRow is the index of the row the hop end or reopen wrote: the newest of its kind at or before the
// change, or -1.
func hopEndRow(rows []map[string]interface{}, trigger string, at time.Time) int {
	kinds := map[string][]string{
		"REJECTED": {"SIGNOFF", "HUMAN_REJECT", "HUMAN_SIGNOFF"},
		"PASSED":   {"SIGNOFF", "HUMAN_ACCEPT", "HUMAN_SIGNOFF"},
		"RETURNED": {"RETURN"},
		"REOPENED": {"REOPEN"},
	}[trigger]
	picked := -1
	var best time.Time
	for i, h := range rows {
		tr, _ := h["trigger"].(string)
		match := false
		for _, k := range kinds {
			match = match || tr == k
		}
		ht := timeOf(h["at"])
		// A second's slack: the change and its transition are written in one transaction.
		if !match || ht.After(at.Add(time.Second)) || ht.Before(best) {
			continue
		}
		best = ht
		picked = i
	}
	return picked
}

// chainedTo is where the transaction that wrote row i left the task: row i's to, followed through the
// later rows the system wrote (actor kind SYSTEM, the routing after a sign-off: AUTHORIZE to QUEUED,
// DELIVER_WAIT, HOLD) whose from is the current to, within the same second's slack as hopEndRow. It
// chains on the actor, not on the trigger names, so a routing trigger added later is followed too.
func chainedTo(rows []map[string]interface{}, i int, at time.Time) string {
	to, _ := rows[i]["to"].(string)
	last := timeOf(rows[i]["at"])
	for _, h := range rows[i+1:] {
		ht := timeOf(h["at"])
		if actorKind(h) != "SYSTEM" || str(h["from"]) != to || ht.After(at.Add(time.Second)) || ht.Before(last) {
			continue
		}
		to, _ = h["to"].(string)
		last = ht
	}
	return to
}

// actorKind is the kind of who wrote a status-history row (SESSION, USER, SYSTEM), or "".
func actorKind(h map[string]interface{}) string {
	a, _ := h["actor"].(map[string]interface{})
	k, _ := a["kind"].(string)
	return k
}

// documentsSince is the task's document rounds published after the instant, oldest first.
func documentsSince(t map[string]interface{}, since time.Time) []watchDocument {
	out := []watchDocument{}
	type dated struct {
		at  time.Time
		doc watchDocument
	}
	var list []dated
	for _, d := range mapsOf(t["documents"]) {
		at := timeOf(d["createdDate"])
		if !at.After(since) {
			continue
		}
		ref, _ := d["document"].(map[string]interface{})
		doc := watchDocument{Release: str(d["uuid"]), PublishedAt: str(d["createdDate"])}
		if ref != nil {
			doc.Specification = str(ref["specification"])
			doc.Round = ref["round"]
			doc.Path = str(ref["path"])
			doc.Advisory, _ = ref["advisory"].(bool)
			doc.Role = str(ref["publishedByRole"])
			if f, _ := ref["reviewItems"].(map[string]interface{}); f != nil {
				doc.Verdict = str(f["verdict"])
			}
		}
		list = append(list, dated{at, doc})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].at.Before(list[j].at) })
	for _, d := range list {
		out = append(out, d.doc)
	}
	return out
}

// questionsTo is the snapshot's open questions that are still the session's to answer (task RD4-14):
// the answering role is one of roles, the task is not COMPLETED or CANCELLED, and the session has
// published no round of a specification the answering role produces on the task since askedAt. A
// question that fails any of them is not listed. The roles print by name, the uuids beside them.
func questionsTo(snap []map[string]interface{}, roles map[string]bool, names map[string]string,
	answers map[string][]string, kept map[string]watchTaskKept) []watchQuestion {
	out := []watchQuestion{}
	for _, e := range snap {
		q, _ := e["waitingOn"].(map[string]interface{})
		if q == nil {
			continue
		}
		answering := str(q["answeringRole"])
		if answering == "" || !roles[answering] {
			continue
		}
		t, _ := e["task"].(map[string]interface{})
		if s := str(t["status"]); s == "COMPLETED" || s == "CANCELLED" {
			continue
		}
		u := str(t["uuid"])
		if answeredBy(kept[u].Mine, answers[answering], timeOf(q["askedAt"])) {
			continue
		}
		asking := str(q["askingRole"])
		out = append(out, watchQuestion{Task: taskName(t), AskingRole: watchRoleName(names, asking), AskingRoleUuid: asking,
			AnsweringRole: watchRoleName(names, answering), AnsweringRoleUuid: answering,
			QuestionsRelease: str(q["questionsRelease"]), AskedAt: str(q["askedAt"]), taskUuid: u, holder: holderOf(e)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].id() < out[j].id() })
	return out
}

// holderOf is the session a snapshot entry says holds the task, or "".
func holderOf(e map[string]interface{}) string {
	h, _ := e["holder"].(map[string]interface{})
	if str(h["kind"]) != watchActorSession {
		return ""
	}
	return str(h["uuid"])
}

// answeredBy says whether the session published, after the instant, a round of one of the answering
// specifications; of any specification but BOARD_QUESTIONS when the answering role declares none.
func answeredBy(m *watchMine, specs []string, asked time.Time) bool {
	if m == nil {
		return false
	}
	for spec, at := range m.Rounds {
		if len(specs) == 0 && spec == "BOARD_QUESTIONS" {
			continue
		}
		if len(specs) > 0 && !contains(specs, spec) {
			continue
		}
		if timeOf(at).After(asked) {
			return true
		}
	}
	return false
}

// watchRoleName is a role config's name, or its uuid when the board's role list does not have it.
func watchRoleName(names map[string]string, uuid string) string {
	if n := names[uuid]; n != "" {
		return n
	}
	return uuid
}

// roleFacts is the board's roles by uuid: each one's name and the specifications it produces.
func roleFacts(roles []map[string]interface{}) (map[string]string, map[string][]string) {
	names, answers := map[string]string{}, map[string][]string{}
	for _, r := range roles {
		u := str(r["uuid"])
		names[u] = str(r["name"])
		for _, o := range mapsOf(r["producesOutputs"]) {
			if s := str(o["specification"]); s != "" {
				answers[u] = append(answers[u], s)
			}
		}
	}
	return names, answers
}

// mineOf is the session's own record on a task as the watch reads it: its last sign-off, and the newest
// round of each specification it published.
func mineOf(t map[string]interface{}, session string) *watchMine {
	m := &watchMine{Rounds: map[string]string{}}
	for _, s := range mapsOf(t["signOffs"]) {
		if str(s["session"]) != session {
			continue
		}
		if at := str(s["signedOffAt"]); m.SignedOff == "" || timeOf(at).After(timeOf(m.SignedOff)) {
			m.SignedOff = at
		}
	}
	for _, d := range mapsOf(t["documents"]) {
		ref, _ := d["document"].(map[string]interface{})
		if ref == nil || str(ref["session"]) != session {
			continue
		}
		spec, at := str(ref["specification"]), str(d["createdDate"])
		if cur, ok := m.Rounds[spec]; !ok || timeOf(at).After(timeOf(cur)) {
			m.Rounds[spec] = at
		}
	}
	return m
}

// timeOf reads a server instant; the zero time when absent or unreadable.
func timeOf(v interface{}) time.Time {
	s, _ := v.(string)
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// watchStateExists says whether a watch's state file is there to read: a first run has none.
func watchStateExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func readWatchState(path string) watchKept {
	var s watchKept
	if path == "" {
		return s
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	if json.Unmarshal(b, &s) != nil {
		return watchKept{}
	}
	return s
}

func writeWatchState(path string, s watchKept) {
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	b, _ := json.Marshal(s)
	_ = os.WriteFile(path, b, 0o600)
}

func (cliWaitClient) scope(session, board string) ([]map[string]interface{}, []map[string]interface{}, error) {
	data, err := sendGraphQLRequest(watchScopeOp, map[string]interface{}{"sessionUuid": session, "boardUuid": board})
	if err != nil {
		return nil, nil, err
	}
	s, _ := data["sessionProgrammatic"].(map[string]interface{})
	if s == nil {
		return nil, nil, fmt.Errorf("session %s not found", session)
	}
	return mapsOf(s["tasksWorked"]), mapsOf(data["agentTaskRoleConfigsProgrammatic"]), nil
}

func (cliWaitClient) sessionOpen(session string) (bool, error) {
	data, err := sendGraphQLRequest(watchSessionOp, map[string]interface{}{"sessionUuid": session})
	if err != nil {
		return false, err
	}
	s, _ := data["sessionProgrammatic"].(map[string]interface{})
	return str(s["status"]) == watchSessionOpen, nil
}

func (cliWaitClient) tasks(uuids []string) ([]map[string]interface{}, error) {
	data, err := sendGraphQLRequest(watchTasksOp, map[string]interface{}{"taskUuids": uuids})
	if err != nil {
		return nil, err
	}
	return mapsOf(data["agentTasksByUuidProgrammatic"]), nil
}
