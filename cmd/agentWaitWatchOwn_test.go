package cmd

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// What a watch wakes a session on is the session's own (task t20261217-063836-18973): --changes own wakes on
// a change only when the task now sits with one of the session's roles or a rejection of its own output
// parked it; an offer already reported does not wake it again within --repeat-offer-after; a question
// wakes only the session that answers it. The cases are the wake audit's of 2026-12-17, wasted and real.

// passedThenRejected is a task the architect (this session) passed at 09:00, a coder passed at 10:00, and
// the tester rejected at 11:30, standing at status and role.
func passedThenRejected(key, status, role string) map[string]interface{} {
	return taskDetail(key, status, role, []map[string]interface{}{
		signOff(me, "architect", "PASSED", "2026-09-27T09:00:00Z"),
		signOff("coder-s", "coder", "PASSED", "2026-09-27T10:00:00Z"),
		signOff("tester-s", "tester", "REJECTED", "2026-09-27T11:30:00Z"),
	}, nil, nil)
}

func ownRun(t *testing.T, o waitOpts, status, role string, detail map[string]interface{}) (int, map[string]interface{}) {
	t.Helper()
	f := &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{snapEntry("RD-1", status, role)}}},
		worked: worked("RD-1"), roles: boardRoles, details: []map[string]map[string]interface{}{{"u-RD-1": detail}}}
	return runWatch(t, o, f)
}

// Audit examples 1 and 6: the tester rejected the coder's work and the task went back to the coder. The
// architect, who signed off on the design earlier, is not woken and the change is not listed.
func TestOwnChangesDoNotWakeOnARejectionThatWentToAnotherRole(t *testing.T) {
	o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
	code, printed := ownRun(t, o, "QUEUED", "coder", passedThenRejected("RD-1", "QUEUED", "coder"))
	if code != waitExitTimeout || len(changesOf(printed)) != 0 {
		t.Errorf("a rejection that went to the coder woke the architect: exit %d, changes %v", code, printed["changes"])
	}
}

// A rejection that sends the task back to one of the session's roles still wakes it, picked up or not.
func TestOwnChangesWakeWhenTheTaskComesBackToTheSessionsRole(t *testing.T) {
	for _, status := range []string{"QUEUED", "ASSIGNED"} {
		o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
		d := taskDetail("RD-1", status, "architect", []map[string]interface{}{
			signOff(me, "architect", "PASSED", "2026-09-27T09:00:00Z"),
			signOff("srev-s", "security_reviewer", "REJECTED", "2026-09-27T11:30:00Z"),
		}, nil, nil)
		code, printed := ownRun(t, o, status, "architect", d)
		ch := changesOf(printed)
		if code != waitExitWork || len(ch) != 1 || ch[0]["new"] != true || ch[0]["trigger"] != "REJECTED" {
			t.Errorf("%s: a rejection back to the architect did not wake it: exit %d, changes %v", status, code, printed["changes"])
		}
	}
}

// A rejection of the session's own output that parked the task (no role's queue) wakes it, marked
// yourOutput; one that parked it after someone else's output does not.
func TestOwnChangesWakeOnAParkedRejectionOfTheSessionsOwnOutput(t *testing.T) {
	o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
	d := taskDetail("RD-1", "AWAITING_COORDINATOR", "tester", []map[string]interface{}{
		signOff(me, "architect", "PASSED", "2026-09-27T09:00:00Z"),
		signOff("tester-s", "tester", "REJECTED", "2026-09-27T11:30:00Z"),
	}, nil, nil)
	code, printed := ownRun(t, o, "AWAITING_COORDINATOR", "tester", d)
	ch := changesOf(printed)
	if code != waitExitWork || len(ch) != 1 || ch[0]["yourOutput"] != true {
		t.Errorf("a parked rejection of the architect's output did not wake it: exit %d, changes %v", code, printed["changes"])
	}

	o = watcher(t, filepath.Join(t.TempDir(), "w.json"))
	code, printed = ownRun(t, o, "AWAITING_COORDINATOR", "tester", passedThenRejected("RD-1", "AWAITING_COORDINATOR", "tester"))
	if code != waitExitTimeout || len(changesOf(printed)) != 0 {
		t.Errorf("a parked rejection of the coder's output woke the architect: exit %d, changes %v", code, printed["changes"])
	}

	// The same parked rejection of its own output, already routed on to another role: not the session's.
	o = watcher(t, filepath.Join(t.TempDir(), "w.json"))
	d = taskDetail("RD-1", "QUEUED", "coder", []map[string]interface{}{
		signOff(me, "architect", "PASSED", "2026-09-27T09:00:00Z"),
		signOff("tester-s", "tester", "REJECTED", "2026-09-27T11:30:00Z"),
	}, nil, nil)
	if code, printed = ownRun(t, o, "QUEUED", "coder", d); code != waitExitTimeout {
		t.Errorf("a rejection routed to the coder woke the architect: exit %d, changes %v", code, printed["changes"])
	}
}

// Audit example 3's other half: the reviewer rejected, the architect's next round passed and went to the
// functional reviewer. The rejecting security reviewer is not woken until the task comes to its role.
func TestOwnChangesDoNotWakeARejectingReviewerUntilTheTaskReachesItsRole(t *testing.T) {
	o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
	o.roles = []string{"security_reviewer"}
	roles := append([]map[string]interface{}{{"uuid": "r-srev", "name": "security_reviewer"}}, boardRoles...)
	srev := []map[string]interface{}{{"uuid": "u-RD-1", "key": "RD-1", "role": "security_reviewer", "board": "b1"}}
	signs := []map[string]interface{}{
		signOff("arch-s", "architect", "PASSED", "2026-09-27T09:00:00Z"),
		signOff(me, "security_reviewer", "REJECTED", "2026-09-27T10:00:00Z"),
		signOff("arch-s", "architect", "PASSED", "2026-09-27T11:30:00Z"),
	}
	atFrev := taskDetail("RD-1", "QUEUED", "functional_reviewer", signs, nil, nil)
	f := &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{snapEntry("RD-1", "QUEUED", "functional_reviewer")}}},
		worked: srev, roles: roles, details: []map[string]map[string]interface{}{{"u-RD-1": atFrev}}}
	if code, printed := runWatch(t, o, f); code != waitExitTimeout {
		t.Fatalf("the next round, at the functional reviewer, woke the security reviewer: exit %d, %v", code, printed["changes"])
	}
	// The functional reviewer passed it on to the security reviewer: the change the session was not woken
	// on is the newest hop end now, and it wakes. (The offer would also come.)
	signs = append(signs, signOff("frev-s", "functional_reviewer", "PASSED", "2026-09-27T11:50:00Z"))
	atSrev := taskDetail("RD-1", "QUEUED", "security_reviewer", signs, nil, nil)
	f = &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{snapEntry("RD-1", "QUEUED", "security_reviewer")}}},
		worked: srev, roles: roles, details: []map[string]map[string]interface{}{{"u-RD-1": atSrev}}}
	code, printed := runWatch(t, o, f)
	if ch := changesOf(printed); code != waitExitWork || len(ch) != 1 || ch[0]["new"] != true {
		t.Errorf("the task at the security reviewer did not wake it: exit %d, changes %v", code, printed["changes"])
	}
}

// A change not reported because the task sat with another role wakes the session once the coordinator
// routes the same task to its role: the change id is the same, but it was never reported.
func TestOwnChangesWakeWhenAnUnreportedChangeIsRoutedToTheSession(t *testing.T) {
	state := filepath.Join(t.TempDir(), "w.json")
	o := watcher(t, state)
	parked := passedThenRejected("RD-1", "AWAITING_COORDINATOR", "tester")
	if code, printed := ownRun(t, o, "AWAITING_COORDINATOR", "tester", parked); code != waitExitTimeout {
		t.Fatalf("parked at the coordinator after the coder's output: exit %d, %v", code, printed["changes"])
	}
	routed := passedThenRejected("RD-1", "QUEUED", "architect")
	code, printed := ownRun(t, o, "QUEUED", "architect", routed)
	if ch := changesOf(printed); code != waitExitWork || len(ch) != 1 || ch[0]["new"] != true {
		t.Errorf("the rejection routed to the architect did not wake it: exit %d, changes %v", code, printed["changes"])
	}
	// Reported once: the next run is quiet and lists it as standing.
	code, printed = ownRun(t, o, "QUEUED", "architect", routed)
	if ch := changesOf(printed); code != waitExitTimeout || len(ch) != 1 || ch[0]["new"] != false {
		t.Errorf("the reported change woke again: exit %d, changes %v", code, printed["changes"])
	}
}

// A reopen to the session's role wakes it under own; --changes none never wakes on a change.
func TestOwnChangesWakeOnAReopenToTheSessionsRoleAndNoneNever(t *testing.T) {
	reopened := func() map[string]interface{} {
		return taskDetail("RD-1", "QUEUED", "architect", []map[string]interface{}{signOff(me, "architect", "PASSED", "2026-09-27T09:00:00Z")}, nil,
			map[string]interface{}{"reopens": []interface{}{map[string]interface{}{"at": "2026-09-27T11:00:00Z", "reason": "again",
				"by": map[string]interface{}{"kind": "USER", "name": "human"}}}})
	}
	o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
	if code, printed := ownRun(t, o, "QUEUED", "architect", reopened()); code != waitExitWork || len(changesOf(printed)) != 1 {
		t.Errorf("a reopen to the architect did not wake it: exit %d, changes %v", code, printed["changes"])
	}
	o = watcher(t, filepath.Join(t.TempDir(), "w.json"))
	o.changes = watchChangesNone
	if code, printed := ownRun(t, o, "QUEUED", "architect", reopened()); code != waitExitTimeout || len(changesOf(printed)) != 0 {
		t.Errorf("--changes none woke on a change: exit %d, changes %v", code, printed["changes"])
	}
}

// A state written before Reported existed holds the change it reported in Change: it is not new again.
func TestAStateWithoutReportedTakesItsChangeAsReported(t *testing.T) {
	state := filepath.Join(t.TempDir(), "w.json")
	o := watcherAll(t, state)
	if code, _ := ownRun(t, o, "QUEUED", "coder", rejected()); code != waitExitWork {
		t.Fatalf("first run: exit %d", code)
	}
	st := readWatchState(state)
	k := st.Tasks["u-RD-1"]
	k.Reported = nil
	st.Tasks["u-RD-1"] = k
	writeWatchState(state, st)
	if code, printed := ownRun(t, o, "QUEUED", "coder", rejected()); code != waitExitTimeout {
		t.Errorf("an old state's change woke again: exit %d, %v", code, printed["changes"])
	}
}

func TestChangesFlagValues(t *testing.T) {
	for in, want := range map[string]watchChanges{"own": watchChangesOwn, "ALL": watchChangesAll, " none ": watchChangesNone} {
		if got, err := watchChangesOf(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	if _, err := watchChangesOf("mine"); err == nil {
		t.Error("--changes mine was taken")
	}
	o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
	if o.changes != watchChangesOwn {
		t.Errorf("the default is %q, not own", o.changes)
	}
	o.offerQuiet = -time.Minute
	if _, err := o.watching(); err == nil {
		t.Error("a negative --repeat-offer-after was taken")
	}
}

// busy is a board where the session holds RD-2: one of its hops runs.
func busy() snaps {
	e := snapEntry("RD-2", "ASSIGNED", "architect")
	e["holder"] = map[string]interface{}{"kind": "SESSION", "uuid": me}
	return snaps{{e}}
}

// offerOf is an offer of task t9 for role, whose newest status-history row is at at.
func offerOf(role, at string) map[string]interface{} {
	return map[string]interface{}{"role": role, "task": map[string]interface{}{"uuid": "t9", "key": "RD-9",
		"statusHistory": []interface{}{
			histRow("NEW", "QUEUED", "2026-09-27T08:00:00Z", "AUTHORIZE", "SYSTEM"),
			histRow("ASSIGNED", "QUEUED", at, "SIGNOFF", "SESSION"),
		}}}
}

// Audit example 4: the architect woke on an offer, started its hop, and re-armed; the hop had not assigned
// yet, so the next poll brought the same offer. It does not wake again within --repeat-offer-after; a new
// round (a new status-history row), another role, or the window passing wakes it.
func TestARepeatOfferDoesNotWakeAgainWithinTheWindow(t *testing.T) {
	state := filepath.Join(t.TempDir(), "w.json")
	o := watcher(t, state)
	o.offerQuiet = 30 * time.Minute
	run := func(offer interface{}, clk *fakeClock) (int, map[string]interface{}) {
		f := &fakeWatch{fakeBoard: &fakeBoard{offers: []interface{}{offer}, snapshots: busy()}, worked: worked(), roles: boardRoles}
		var out bytesBuffer
		code := runWait(o, f, clk, &out)
		return code, out.object(t)
	}
	clk := start()
	if code, printed := run(offerOf("architect", "2026-09-27T11:00:00Z"), clk); code != waitExitWork || printed["offer"] == nil || printed["offerRepeat"] != nil {
		t.Fatalf("the first offer: exit %d, %v", code, printed)
	}
	if st := readWatchState(state); st.Offer == nil || st.Offer.Id == "" {
		t.Fatalf("the state keeps no offer: %+v", st)
	}
	// The same offer, 2 minutes later: the run times out instead (3 min timeout).
	clk.t = clk.t.Add(2 * time.Minute)
	if code, printed := run(offerOf("architect", "2026-09-27T11:00:00Z"), clk); code != waitExitTimeout {
		t.Errorf("the repeated offer woke it: exit %d, %v", code, printed)
	}
	// A new round of the same task: a new row.
	if code, _ := run(offerOf("architect", "2026-09-27T12:01:00Z"), clk); code != waitExitWork {
		t.Errorf("a new round of the offered task did not wake: exit %d", code)
	}
	// The same task for another role.
	if code, _ := run(offerOf("tester", "2026-09-27T12:01:00Z"), clk); code != waitExitWork {
		t.Errorf("the task offered for another role did not wake: exit %d", code)
	}
	// The window passed: the offer still stands, and it wakes once more.
	clk.t = clk.t.Add(31 * time.Minute)
	if code, _ := run(offerOf("tester", "2026-09-27T12:01:00Z"), clk); code != waitExitWork {
		t.Errorf("the offer past the window did not wake: exit %d", code)
	}
	// And with --repeat-offer-after 0 every poll with an offer wakes, as before.
	o.offerQuiet = 0
	if code, _ := run(offerOf("tester", "2026-09-27T12:01:00Z"), clk); code != waitExitWork {
		t.Errorf("--repeat-offer-after 0: the repeat did not wake: exit %d", code)
	}
}

// A repeat offer prints, marked offerRepeat, when something else wakes the session, and that wake does
// not restart the window.
func TestARepeatOfferPrintsWhenAnotherReasonWakes(t *testing.T) {
	state := filepath.Join(t.TempDir(), "w.json")
	o := watcher(t, state)
	o.offerQuiet = 30 * time.Minute
	clk := start()
	f := &fakeWatch{fakeBoard: &fakeBoard{offers: []interface{}{offerOf("architect", "2026-09-27T11:00:00Z")}, snapshots: busy()},
		worked: worked(), roles: boardRoles}
	var out bytesBuffer
	if code := runWait(o, f, clk, &out); code != waitExitWork {
		t.Fatalf("first offer: exit %d", code)
	}
	first := readWatchState(state).Offer
	clk.t = clk.t.Add(time.Minute)
	f = &fakeWatch{fakeBoard: &fakeBoard{offers: []interface{}{offerOf("architect", "2026-09-27T11:00:00Z")}, snapshots: busy(),
		pages: []eventPage{{Events: []map[string]interface{}{{"seq": float64(5), "kind": "PAUSED"}}}}}, worked: worked(), roles: boardRoles}
	out = bytesBuffer{}
	code := runWait(o, f, clk, &out)
	printed := out.object(t)
	if code != waitExitWork || printed["offer"] == nil || printed["offerRepeat"] != true || len(mapsOf(printed["events"])) != 1 {
		t.Errorf("the pause with a repeat offer: exit %d, %v", code, printed)
	}
	if st := readWatchState(state).Offer; st == nil || st.Id != first.Id || st.At != first.At {
		t.Errorf("the repeat restarted the window: %+v, was %+v", st, first)
	}
}

// The audit's deferred offers: the seat was offered a task while its hop slots were full, put it off, and
// re-armed. When one of its hops ends (a task it held leaves it), the same offer wakes it again at once.
func TestARepeatOfferWakesOnceATaskTheSessionHeldLeftIt(t *testing.T) {
	state := filepath.Join(t.TempDir(), "w.json")
	o := watcher(t, state)
	o.offerQuiet = 30 * time.Minute
	held := func(keys ...string) snaps {
		var s []map[string]interface{}
		for _, k := range keys {
			e := snapEntry(k, "ASSIGNED", "architect")
			e["holder"] = map[string]interface{}{"kind": "SESSION", "uuid": me}
			s = append(s, e)
		}
		other := snapEntry("RD-8", "ASSIGNED", "coder")
		other["holder"] = map[string]interface{}{"kind": "SESSION", "uuid": "coder-s"}
		return snaps{append(s, other)}
	}
	clk := start()
	run := func(board snaps) int {
		f := &fakeWatch{fakeBoard: &fakeBoard{offers: []interface{}{offerOf("architect", "2026-09-27T11:00:00Z")}, snapshots: board},
			worked: worked(), roles: boardRoles}
		var out bytesBuffer
		return runWait(o, f, clk, &out)
	}
	if code := run(held("RD-2", "RD-3")); code != waitExitWork {
		t.Fatalf("the first offer: exit %d", code)
	}
	if st := readWatchState(state).Offer; st == nil || len(st.Held) != 2 {
		t.Fatalf("the state keeps the held tasks: %+v", st)
	}
	clk.t = clk.t.Add(time.Minute)
	// Both hops still run (and another session's task moved): quiet.
	if code := run(held("RD-2", "RD-3")); code != waitExitTimeout {
		t.Errorf("the repeat with both tasks still held woke: exit %d", code)
	}
	// The session took one more task: still quiet.
	if code := run(held("RD-2", "RD-3", "RD-4")); code != waitExitTimeout {
		t.Errorf("the repeat with one more task held woke: exit %d", code)
	}
	// RD-3's hop ended: the repeat wakes.
	if code := run(held("RD-2", "RD-4")); code != waitExitWork {
		t.Errorf("the repeat after a held task left the session did not wake: exit %d", code)
	}
}

// A session that held nothing when it was woken on an offer had nothing keeping it from the offer: a
// repeat means its take failed or it restarted, and it wakes at once.
func TestARepeatOfferWakesAnIdleSession(t *testing.T) {
	state := filepath.Join(t.TempDir(), "w.json")
	o := watcher(t, state)
	o.offerQuiet = 30 * time.Minute
	clk := start()
	for i := 0; i < 2; i++ {
		f := &fakeWatch{fakeBoard: &fakeBoard{offers: []interface{}{offerOf("architect", "2026-09-27T11:00:00Z")}, snapshots: snaps{{}}},
			worked: worked(), roles: boardRoles}
		var out bytesBuffer
		if code := runWait(o, f, clk, &out); code != waitExitWork {
			t.Errorf("run %d: the offer to an idle session did not wake it: exit %d", i, code)
		}
		clk.t = clk.t.Add(time.Minute)
	}
}

// A rejection back to the session's role that another session of the role already took up is that
// session's work: it does not wake this one.
func TestOwnChangesDoNotWakeWhenAnotherSessionHoldsTheTask(t *testing.T) {
	d := taskDetail("RD-1", "ASSIGNED", "architect", []map[string]interface{}{
		signOff(me, "architect", "PASSED", "2026-09-27T09:00:00Z"),
		signOff("srev-s", "security_reviewer", "REJECTED", "2026-09-27T11:30:00Z"),
	}, nil, nil)
	for holder, want := range map[string]int{"arch-b": waitExitTimeout, me: waitExitWork} {
		o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
		e := snapEntry("RD-1", "ASSIGNED", "architect")
		e["holder"] = map[string]interface{}{"kind": "SESSION", "uuid": holder}
		f := &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{e}}}, worked: worked("RD-1"), roles: boardRoles,
			details: []map[string]map[string]interface{}{{"u-RD-1": d}}}
		if code, printed := runWatch(t, o, f); code != want {
			t.Errorf("held by %s: exit %d, want %d: %v", holder, code, want, printed["changes"])
		}
	}
}

// A reopen between the session's pass and the rejection makes the rejected output not the session's.
func TestYourOutputIsNotTheSessionsAfterAReopen(t *testing.T) {
	d := taskDetail("RD-1", "AWAITING_COORDINATOR", "tester", []map[string]interface{}{
		signOff(me, "architect", "PASSED", "2026-09-27T09:00:00Z"),
		signOff("tester-s", "tester", "REJECTED", "2026-09-27T11:30:00Z"),
	}, nil, map[string]interface{}{"reopens": []interface{}{map[string]interface{}{"at": "2026-09-27T10:00:00Z",
		"by": map[string]interface{}{"kind": "USER", "name": "human"}}}})
	if ch := changeOf(d, me); ch == nil || ch.YourOutput {
		t.Errorf("a rejection after a reopen is credited to the session's pass: %+v", ch)
	}
}

// questionOn is a snapshot entry for RD-4 with a tester's question to the coder role, held by holder.
func questionOn(holder string) map[string]interface{} {
	e := snapEntry("RD-4", "ASSIGNED", "tester")
	e["waitingOn"] = map[string]interface{}{"askingRole": "r-tester", "answeringRole": "r-coder",
		"questionsRelease": "rel-q-RD-4", "askedAt": "2026-09-27T11:00:00Z"}
	if holder != "" {
		e["holder"] = map[string]interface{}{"kind": "SESSION", "uuid": holder}
	}
	return e
}

func coderWatch(t *testing.T, holder string, detail map[string]interface{}, closed ...string) (int, map[string]interface{}) {
	t.Helper()
	o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
	o.roles = []string{"coder"}
	details := []map[string]map[string]interface{}{{}}
	if detail != nil {
		details = []map[string]map[string]interface{}{{"u-RD-4": detail}}
	}
	f := &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{questionOn(holder)}}}, roles: producingRoles, details: details,
		closed: map[string]bool{}}
	for _, c := range closed {
		f.closed[c] = true
	}
	return runWatch(t, o, f)
}

// Audit example 5: two coder seats share the role. A question to the coder wakes the coder that signed
// off on the task last, not the other one, nor one that only handed the task back.
func TestAQuestionWakesOnlyTheSessionThatAnswersIt(t *testing.T) {
	signs := func(last string) map[string]interface{} {
		return taskDetail("RD-4", "ASSIGNED", "tester", []map[string]interface{}{
			signOff("coder-a", "coder", "PASSED", "2026-09-27T09:00:00Z"),
			signOff(last, "coder", "PASSED", "2026-09-27T10:00:00Z"),
		}, nil, map[string]interface{}{"assignment": map[string]interface{}{"session": "tester-s", "role": "tester"},
			"returns": []interface{}{map[string]interface{}{"session": me, "role": "coder", "returnedAt": "2026-09-27T08:00:00Z"}}})
	}
	if code, printed := coderWatch(t, "tester-s", signs("coder-b")); code != waitExitTimeout || len(questionsOf(printed)) != 0 {
		t.Errorf("another coder signed off last: exit %d, questions %v", code, printed["questions"])
	}
	if code, printed := coderWatch(t, "tester-s", signs(me)); code != waitExitWork || len(questionsOf(printed)) != 1 {
		t.Errorf("this coder signed off last: exit %d, questions %v", code, printed["questions"])
	}
	// The coder that signed off last has closed (an idle close, a seat restart): every coder wakes, as before.
	if code, printed := coderWatch(t, "tester-s", signs("coder-b"), "coder-b"); code != waitExitWork || len(questionsOf(printed)) != 1 {
		t.Errorf("the last signer closed: exit %d, questions %v", code, printed["questions"])
	}
	// The session holds the task: no read needed, it wakes.
	if code, _ := coderWatch(t, me, nil); code != waitExitWork {
		t.Errorf("the session holding the task was not woken: exit %d", code)
	}
	// Another session holds it as the coder: that one answers.
	held := taskDetail("RD-4", "ASSIGNED", "coder", nil, nil, map[string]interface{}{"assignment": map[string]interface{}{"session": "coder-b", "role": "coder"}})
	if code, _ := coderWatch(t, "coder-b", held); code != waitExitTimeout {
		t.Errorf("another coder holds the task: exit %d", code)
	}
	// No coder ever signed off on it: every coder is woken, as before.
	none := taskDetail("RD-4", "ASSIGNED", "tester", nil, nil, nil)
	if code, _ := coderWatch(t, "tester-s", none); code != waitExitWork {
		t.Errorf("no coder signed off: exit %d", code)
	}
}

// A run's "not mine" on a question is taken again when the task's holder changes or after an hour: the
// session took the task up, or the coder that signed off last closed during a long wait.
func TestAQuestionNotTheSessionsIsDecidedAgain(t *testing.T) {
	o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
	o.roles = []string{"coder"}
	o.timeout = 10 * time.Minute
	signed := taskDetail("RD-4", "ASSIGNED", "tester", []map[string]interface{}{signOff("coder-b", "coder", "PASSED", "2026-09-27T10:00:00Z")}, nil,
		map[string]interface{}{"assignment": map[string]interface{}{"session": "tester-s", "role": "tester"}})
	// Held by the tester for two polls, then by this session.
	f := &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{questionOn("tester-s")}, {questionOn("tester-s")}, {questionOn(me)}}},
		roles: producingRoles, details: []map[string]map[string]interface{}{{"u-RD-4": signed}}, closed: map[string]bool{}}
	code, printed := runWatch(t, o, f)
	if code != waitExitWork || len(questionsOf(printed)) != 1 || f.polls != 3 {
		t.Errorf("the session took the task up: exit %d after %d polls, questions %v", code, f.polls, printed["questions"])
	}
	// coder-b closes while the wait runs: an hour on, the decision is taken again and the session wakes.
	o = watcher(t, filepath.Join(t.TempDir(), "w.json"))
	o.roles = []string{"coder"}
	o.timeout = 3 * time.Hour
	f = &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{questionOn("tester-s")}}},
		roles: producingRoles, details: []map[string]map[string]interface{}{{"u-RD-4": signed}}, closed: map[string]bool{}}
	clk := start()
	closer := &closingClock{fakeClock: clk, f: f, at: clk.t.Add(10 * time.Minute)}
	var out bytesBuffer
	if code := runWait(o, f, closer, &out); code != waitExitWork || clk.t.Before(closer.at.Add(50*time.Minute)) {
		t.Errorf("the closed answerer: exit %d at %v", code, clk.t)
	}
}

// closingClock closes coder-b on the fake board once the clock passes at.
type closingClock struct {
	*fakeClock
	f  *fakeWatch
	at time.Time
}

func (c *closingClock) sleep(d time.Duration) {
	c.fakeClock.sleep(d)
	if !c.t.Before(c.at) {
		c.f.closed["coder-b"] = true
	}
}

// ALERT and PAUSED still wake every worker: the board's events name no task and no role.
func TestOwnStillWakesOnAlertAndPaused(t *testing.T) {
	for _, kind := range []string{"ALERT", "PAUSED"} {
		o := watcher(t, filepath.Join(t.TempDir(), "w.json"))
		f := &fakeWatch{fakeBoard: &fakeBoard{snapshots: snaps{{}}, pages: []eventPage{{Events: []map[string]interface{}{{"seq": float64(3), "kind": kind, "message": "sandbox deploy needed"}}}}},
			worked: worked(), roles: boardRoles}
		if code, _ := runWatch(t, o, f); code != waitExitWork {
			t.Errorf("%s did not wake: exit %d", kind, code)
		}
	}
}

// bytesBuffer is what a run printed, read back as the one JSON object it prints.
type bytesBuffer struct{ bytes.Buffer }

func (b *bytesBuffer) object(t *testing.T) map[string]interface{} {
	t.Helper()
	var printed map[string]interface{}
	if err := json.Unmarshal(b.Bytes(), &printed); err != nil {
		t.Fatalf("printed %q: %v", b.String(), err)
	}
	return printed
}
