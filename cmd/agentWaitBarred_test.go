package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// The barred field of wait and task next (task TPF-392, design TPF-390 3.4, tests T-5342 to T-5347 and T-5349).

const barredSession = "s1"

// barredAnswers is the notice side of a fake board: one answer per call (the last repeats), the clock time of each
// call, and an error per call when set.
type barredAnswers struct {
	clk     *fakeClock
	answers [][]map[string]interface{}
	errs    []error
	at      []time.Time
}

func (b *barredAnswers) barred(session, board string, roles []string) ([]map[string]interface{}, error) {
	i := len(b.at)
	b.at = append(b.at, b.clk.now())
	if i < len(b.errs) && b.errs[i] != nil {
		return nil, b.errs[i]
	}
	if i >= len(b.answers) {
		i = len(b.answers) - 1
	}
	if i < 0 {
		return nil, nil
	}
	return b.answers[i], nil
}

// barredBoard is a worker's board that also answers the notice.
type barredBoard struct {
	*fakeBoard
	*barredAnswers
}

// barredWatchBoard is the same for a watch.
type barredWatchBoard struct {
	*fakeWatch
	*barredAnswers
}

func barredEntry(key, lastSignOffAt string) map[string]interface{} {
	return map[string]interface{}{"task": "u-" + key, "key": key, "board": "b1", "role": "tester", "roleUuid": "r-tester",
		"reason": "SAME_AGENT_AS_LAST_SIGNOFF", "lastSignOffRole": "tester", "lastSignOffAt": lastSignOffAt,
		"queuedSince": "2026-12-12T14:01:14Z",
		"message": key + " is queued for tester, but this agent made the task's last sign-off (tester, " + lastSignOffAt +
			") and tester requires a distinct agent. This seat can do nothing about it: the coordinator seat or a person" +
			" with write access to the board can allow it with 'rearm agent task allow-same-agent', or a seat of another" +
			" agent can take the task."}
}

// barredState writes the session's local state, as session open leaves it on this host.
func barredState(t *testing.T) {
	t.Helper()
	if err := writeAgentState(&agentSessionState{SessionUuid: barredSession, ClientSessionId: "client-" + barredSession}); err != nil {
		t.Fatal(err)
	}
}

// resetBarred puts the process switches back after the test.
func resetBarred(t *testing.T) {
	t.Helper()
	barredQueryOff, barredFailureTold, sameAgentShowOff = false, false, false
	t.Cleanup(func() { barredQueryOff, barredFailureTold, sameAgentShowOff = false, false, false })
}

func barredWorker(t *testing.T, interval int, timeout time.Duration) waitOpts {
	t.Helper()
	o, err := waitOptsOf(barredSession, "b1", []string{"tester"}, false, 0, interval, timeout, "")
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// runBarred runs the wait and returns its exit, what it printed (decoded) and its stderr.
func runBarred(t *testing.T, o waitOpts, c waitClient, clk *fakeClock) (int, interface{}, string) {
	t.Helper()
	var out bytes.Buffer
	var code int
	stderr := captureStderr(t, func() { code = runWait(o, c, clk, &out) })
	var printed interface{}
	if err := json.Unmarshal(out.Bytes(), &printed); err != nil {
		t.Fatalf("printed %q: %v", out.String(), err)
	}
	return code, printed, stderr
}

func barredLines(stderr string) []string {
	var out []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "rearm: ") {
			out = append(out, l)
		}
	}
	return out
}

// T-5342: told once on stderr; the timeout object carries the entry with new true; a second run on the same state
// is not told and prints new false; a later sign-off on the task is told again.
func TestABarredTaskIsToldOnceAndPrintedAtTheTimeout(t *testing.T) {
	withStateDir(t)
	resetBarred(t)
	barredState(t)
	first := barredEntry("TPF-1", "2026-12-11T23:46:00Z")
	run := func(entry map[string]interface{}) (int, map[string]interface{}, []string, *fakeBoard) {
		clk := start()
		f := &fakeBoard{offers: []interface{}{nil}}
		code, printed, stderr := runBarred(t, barredWorker(t, 60, 30*time.Minute), barredBoard{f,
			&barredAnswers{clk: clk, answers: [][]map[string]interface{}{{entry}}}}, clk)
		obj, _ := printed.(map[string]interface{})
		return code, obj, barredLines(stderr), f
	}

	code, obj, lines, f := run(first)
	if code != waitExitTimeout || obj["timeout"] != true {
		t.Fatalf("first run: exit %d, %v", code, obj)
	}
	if len(f.nextCalls) < 25 {
		t.Errorf("the wait ended before its timeout: %d polls", len(f.nextCalls))
	}
	if want := []string{"rearm: " + first["message"].(string)}; !reflect.DeepEqual(lines, want) {
		t.Errorf("first run stderr %q, want the server's sentence once", lines)
	}
	barred := mapsOf(obj["barred"])
	if len(barred) != 1 || barred[0]["new"] != true || barred[0]["key"] != "TPF-1" || barred[0]["message"] != first["message"] ||
		barred[0]["lastSignOffAt"] != "2026-12-11T23:46:00Z" || barred[0]["reason"] != "SAME_AGENT_AS_LAST_SIGNOFF" {
		t.Fatalf("first run barred %v", obj["barred"])
	}
	if got := findStateBySessionUuid(barredSession).BarredTold; !reflect.DeepEqual(got, map[string]string{"u-TPF-1": "2026-12-11T23:46:00Z"}) {
		t.Errorf("state kept %v", got)
	}

	code, obj, lines, _ = run(first)
	if code != waitExitTimeout || len(lines) != 0 {
		t.Fatalf("second run: exit %d, stderr %q", code, lines)
	}
	if barred := mapsOf(obj["barred"]); len(barred) != 1 || barred[0]["new"] != false {
		t.Errorf("second run barred %v, want the entry with new false", obj["barred"])
	}

	later := barredEntry("TPF-1", "2026-12-12T16:10:00Z")
	code, obj, lines, _ = run(later)
	if code != waitExitTimeout || len(lines) != 1 || !strings.Contains(lines[0], "2026-12-12T16:10:00Z") {
		t.Fatalf("third run: exit %d, stderr %q", code, lines)
	}
	if barred := mapsOf(obj["barred"]); len(barred) != 1 || barred[0]["new"] != true {
		t.Errorf("third run barred %v", obj["barred"])
	}
}

// T-5342 (no state on this host): a session opened elsewhere is told once per run.
func TestASessionWithoutLocalStateIsToldOncePerRun(t *testing.T) {
	withStateDir(t)
	resetBarred(t)
	for run := 0; run < 2; run++ {
		clk := start()
		entry := barredEntry("TPF-1", "2026-12-11T23:46:00Z")
		_, _, stderr := runBarred(t, barredWorker(t, 60, 30*time.Minute), barredBoard{&fakeBoard{offers: []interface{}{nil}},
			&barredAnswers{clk: clk, answers: [][]map[string]interface{}{{entry}}}}, clk)
		if lines := barredLines(stderr); len(lines) != 1 {
			t.Errorf("run %d: stderr %q, want the line once", run, lines)
		}
	}
}

// T-5343: with nothing barred the timeout prints exactly {"timeout": true}; an offer prints exactly the offer.
func TestNothingBarredLeavesTheOutputsAsTheyWere(t *testing.T) {
	withStateDir(t)
	resetBarred(t)
	barredState(t)
	clk := start()
	var out bytes.Buffer
	code := runWait(barredWorker(t, 60, 10*time.Minute), barredBoard{&fakeBoard{offers: []interface{}{nil}},
		&barredAnswers{clk: clk, answers: [][]map[string]interface{}{{}}}}, clk, &out)
	if code != waitExitTimeout || strings.Join(strings.Fields(out.String()), "") != `{"timeout":true}` {
		t.Errorf("exit %d, printed %q", code, out.String())
	}

	offer := map[string]interface{}{"task": map[string]interface{}{"uuid": "t1"}, "role": "tester"}
	clk = start()
	b := &barredAnswers{clk: clk, answers: [][]map[string]interface{}{{barredEntry("TPF-1", "2026-12-11T23:46:00Z")}}}
	code, printed, _ := runBarred(t, barredWorker(t, 60, 10*time.Minute), barredBoard{&fakeBoard{offers: []interface{}{nil, offer}}, b}, clk)
	if code != waitExitWork || !reflect.DeepEqual(printed, map[string]interface{}{"task": map[string]interface{}{"uuid": "t1"}, "role": "tester"}) {
		t.Errorf("exit %d, printed %v: the offer exactly as today", code, printed)
	}
}

// T-5344: an older server's answer switches the notice off silently after one request; any other failure prints one
// line once; neither fails a poll, even with --max-failures 1.
func TestANoticeFailureNeverFailsThePoll(t *testing.T) {
	withStateDir(t)
	undefined := errors.New(`Validation error (FieldUndefined@[agentTasksBarredProgrammatic]) : Field 'agentTasksBarredProgrammatic' in type 'Query' is undefined`)
	for name, c := range map[string]struct {
		err   error
		lines int
	}{
		"older server": {undefined, 0},
		"transport":    {errors.New("dial tcp: connection refused"), 1},
	} {
		resetBarred(t)
		clk := start()
		o, err := barredWorker(t, 30, 20*time.Minute).failingAfter(1)
		if err != nil {
			t.Fatal(err)
		}
		b := &barredAnswers{clk: clk, errs: []error{c.err, c.err, c.err, c.err, c.err, c.err}}
		code, printed, stderr := runBarred(t, o, barredBoard{&fakeBoard{offers: []interface{}{nil}}, b}, clk)
		if code != waitExitTimeout {
			t.Errorf("%s: exit %d, want the timeout", name, code)
		}
		if obj, _ := printed.(map[string]interface{}); len(obj) != 1 {
			t.Errorf("%s: printed %v", name, printed)
		}
		if lines := barredLines(stderr); len(lines) != c.lines {
			t.Errorf("%s: stderr %q, want %d line(s)", name, lines, c.lines)
		}
		if strings.Contains(stderr, "poll failed") {
			t.Errorf("%s: a notice failure counted as a failed poll: %q", name, stderr)
		}
		if name == "older server" && len(b.at) != 1 {
			t.Errorf("older server: asked %d times, want once in the run", len(b.at))
		}
		if name == "transport" && len(b.at) < 2 {
			t.Errorf("transport: asked %d times, want it asked again at the next interval due", len(b.at))
		}
	}
}

// T-5345: asked at the first poll without an offer and then at most every 5 minutes; never by a coordinator; not
// at a poll that brought an offer.
func TestTheNoticeIsAskedAtMostEveryFiveMinutes(t *testing.T) {
	withStateDir(t)
	resetBarred(t)
	clk := start()
	b := &barredAnswers{clk: clk, answers: [][]map[string]interface{}{{}}}
	f := &fakeBoard{offers: []interface{}{nil}}
	runBarred(t, barredWorker(t, 30, 20*time.Minute), barredBoard{f, b}, clk)
	if len(b.at) < 3 || !b.at[0].Equal(start().t) {
		t.Fatalf("asked at %v, want the first poll and then again", b.at)
	}
	for i := 1; i < len(b.at); i++ {
		if gap := b.at[i].Sub(b.at[i-1]); gap < barredEvery {
			t.Errorf("asked %v after the previous one", gap)
		}
	}
	if len(f.nextCalls) <= len(b.at) {
		t.Errorf("%d polls, %d notices: it is asked on every poll", len(f.nextCalls), len(b.at))
	}

	clk = start()
	b = &barredAnswers{clk: clk, answers: [][]map[string]interface{}{{barredEntry("TPF-1", "2026-12-11T23:46:00Z")}}}
	var out bytes.Buffer
	runWait(coordinator(t), barredBoard{&fakeBoard{snapshots: snaps{{}}}, b}, clk, &out)
	if len(b.at) != 0 {
		t.Errorf("a coordinator wait asked the notice %d times", len(b.at))
	}

	clk = start()
	b = &barredAnswers{clk: clk, answers: [][]map[string]interface{}{{}}}
	offer := map[string]interface{}{"task": map[string]interface{}{"uuid": "t1"}, "role": "tester"}
	runBarred(t, barredWorker(t, 30, 20*time.Minute), barredBoard{&fakeBoard{offers: []interface{}{offer}}, b}, clk)
	if len(b.at) != 0 {
		t.Errorf("asked %d times on a poll with an offer", len(b.at))
	}
}

// T-5346: a watch does not end on a barred entry alone; it ends on the ALERT with the event and barred; without
// an entry the object has no barred key; the watch state file keeps the keys it has today.
func TestAWatchCarriesBarredButDoesNotEndOnIt(t *testing.T) {
	withStateDir(t)
	seq := func(n int64) *int64 { return &n }
	watchRun := func(entries []map[string]interface{}) (int, map[string]interface{}, int, []string) {
		resetBarred(t)
		state := filepath.Join(t.TempDir(), "w.json")
		clk := start()
		fw := &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{}}, pages: []eventPage{
			{NextAfter: seq(1)}, {NextAfter: seq(1)},
			{Events: []map[string]interface{}{{"seq": float64(2), "kind": "ALERT", "message": "TPF-1 is queued for tester and no agent may take it"}}, NextAfter: seq(2)}}},
			worked: worked(), roles: boardRoles}
		var out bytes.Buffer
		var code int
		_ = captureStderr(t, func() {
			code = runWait(watcher(t, state), barredWatchBoard{fw, &barredAnswers{clk: clk, answers: [][]map[string]interface{}{entries}}}, clk, &out)
		})
		var printed map[string]interface{}
		if err := json.Unmarshal(out.Bytes(), &printed); err != nil {
			t.Fatalf("printed %q: %v", out.String(), err)
		}
		raw, err := os.ReadFile(state)
		if err != nil {
			t.Fatal(err)
		}
		var kept map[string]interface{}
		if err := json.Unmarshal(raw, &kept); err != nil {
			t.Fatal(err)
		}
		var keys []string
		for k := range kept {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return code, printed, len(fw.nextCalls), keys
	}
	code, printed, polls, withKeys := watchRun([]map[string]interface{}{barredEntry("TPF-1", "2026-12-11T23:46:00Z")})
	if code != waitExitWork || polls != 3 {
		t.Fatalf("exit %d after %d polls, want the ALERT's poll (the third) to end it", code, polls)
	}
	if events := mapsOf(printed["events"]); len(events) != 1 || events[0]["kind"] != "ALERT" {
		t.Errorf("events %v", printed["events"])
	}
	if barred := mapsOf(printed["barred"]); len(barred) != 1 || barred[0]["key"] != "TPF-1" || barred[0]["new"] != true {
		t.Errorf("barred %v", printed["barred"])
	}
	code, printed, _, withoutKeys := watchRun(nil)
	if _, has := printed["barred"]; code != waitExitWork || has {
		t.Errorf("without a barred entry: exit %d, object %v", code, printed)
	}
	if !reflect.DeepEqual(withKeys, withoutKeys) {
		t.Errorf("the watch state file keys %v with a barred entry, %v without", withKeys, withoutKeys)
	}
	for _, k := range withKeys {
		if strings.Contains(strings.ToLower(k), "barred") {
			t.Errorf("the watch state file holds %s", k)
		}
	}
}

// T-5349: a watched task whose history gains an ALLOW_SAME_AGENT row makes no change and no wake.
func TestAnAllowanceRowIsNoWatchChange(t *testing.T) {
	resetBarred(t)
	allowed := taskDetail("RD-1", "QUEUED", "architect", []map[string]interface{}{
		signOff(me, "architect", "PASSED", "2026-09-27T09:00:00Z")}, nil,
		map[string]interface{}{"statusHistory": []interface{}{
			histRow("QUEUED", "ASSIGNED", "2026-09-27T08:00:00Z", "ASSIGN", "SESSION"),
			histRow("ASSIGNED", "AWAITING_COORDINATOR", "2026-09-27T09:00:00.030Z", "SIGNOFF", "SESSION"),
			histRow("AWAITING_COORDINATOR", "QUEUED", "2026-09-27T09:00:00.037Z", "AUTHORIZE", "SYSTEM"),
			histRow("QUEUED", "QUEUED", "2026-09-27T10:00:00Z", "ALLOW_SAME_AGENT", "SESSION"),
		}})
	if c := changeOf(allowed, me); c != nil {
		t.Fatalf("an allowance row made a change: %+v", c)
	}
	o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
	f := &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{snapEntry("RD-1", "QUEUED", "architect")}}},
		worked: worked("RD-1"), roles: boardRoles, details: []map[string]map[string]interface{}{{"u-RD-1": allowed}}}
	if code, printed := runWatch(t, o, f); code != waitExitTimeout || len(changesOf(printed)) != 0 {
		t.Errorf("exit %d, changes %v", code, printed["changes"])
	}
}

// nextServer answers task next by operation name: the offer (null when nil), and the notice's entries.
type nextServer struct {
	mu      sync.Mutex
	ops     []string
	offer   map[string]interface{}
	entries []map[string]interface{}
}

func (s *nextServer) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		s.ops = append(s.ops, req.OperationName)
		s.mu.Unlock()
		data := map[string]interface{}{}
		switch req.OperationName {
		case "AgentTasksBarredProgrammatic":
			data["agentTasksBarredProgrammatic"] = s.entries
		default:
			var offer interface{}
			if s.offer != nil {
				offer = s.offer
			}
			data["agentTaskNextProgrammatic"] = offer
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": data})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (s *nextServer) sent(op string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, o := range s.ops {
		if o == op {
			n++
		}
	}
	return n
}

// T-5347: task next prints null and the line once per state; with an offer it prints the offer and asks nothing.
func TestTaskNextTellsABarredTaskOnce(t *testing.T) {
	withStateDir(t)
	resetBarred(t)
	barredState(t)
	entry := barredEntry("TPF-1", "2026-12-11T23:46:00Z")
	s := &nextServer{entries: []map[string]interface{}{entry}}
	useFake(t, s.serve(t))
	taskSessionUuid = barredSession
	for run, wantLines := range []int{1, 0} {
		out, errOut := both(t, func() { agentTaskNextCmd.Run(agentTaskNextCmd, nil) })
		if strings.TrimSpace(out) != "null" {
			t.Errorf("run %d: stdout %q, want null", run, out)
		}
		if lines := barredLines(errOut); len(lines) != wantLines || (wantLines == 1 && lines[0] != "rearm: "+entry["message"].(string)) {
			t.Errorf("run %d: stderr %q, want %d line(s)", run, errOut, wantLines)
		}
	}
	if s.sent("AgentTasksBarredProgrammatic") != 2 {
		t.Errorf("the notice was sent %d times, want once per poll without an offer", s.sent("AgentTasksBarredProgrammatic"))
	}

	s.offer = pvOffer(nil)
	before := s.sent("AgentTasksBarredProgrammatic")
	out, _ := both(t, func() { agentTaskNextCmd.Run(agentTaskNextCmd, nil) })
	var printed map[string]interface{}
	if err := json.Unmarshal([]byte(out), &printed); err != nil || printed["role"] != "coder" {
		t.Errorf("with an offer stdout %q (%v)", out, err)
	}
	if s.sent("AgentTasksBarredProgrammatic") != before {
		t.Error("the notice was sent on a poll with an offer")
	}
}
