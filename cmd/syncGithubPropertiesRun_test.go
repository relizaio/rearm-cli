package cmd

// The run of syncgithubproperties against the fake GitHub and the fake batch sender (task CPROP-17,
// design CPROP-4 round 5 section 4.4).

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
)

const (
	kChanged   = rearm.RepositoryPropertiesOutcomeKindChanged
	kUnchanged = rearm.RepositoryPropertiesOutcomeKindUnchanged
	kSkipped   = rearm.RepositoryPropertiesOutcomeKindSkippedNotRegistered
	kRefused   = rearm.RepositoryPropertiesOutcomeKindRefused
)

// defaultWorld: api (team=core, lang=[java,ts]) CHANGED, web (team=web) UNCHANGED, old (no
// property) not registered, gone (null values only) CHANGED and cleared.
func defaultWorld(t *testing.T) (*fakeGitHub, *fakeReARM) {
	gh := newFakeGitHub(t, ghAnswer{body: fixture(t, "default.json")})
	rf := newFakeReARM()
	rf.repos["github.com/acme/api"] = stored{outcome: kChanged, uri: "github.com/acme/api"}
	rf.repos["github.com/acme/web"] = stored{outcome: kUnchanged, uri: "github.com/acme/web"}
	rf.repos["github.com/acme/gone"] = stored{outcome: kChanged, uri: "github.com/acme/gone", cleared: true}
	rf.listing = []string{"github.com/acme/api", "github.com/acme/gone", "github.com/acme/web"}
	return gh, rf
}

var defaultEntries = []wantEntry{
	{"github.com/acme/api", []kv{{"team", "core"}, {"lang", "java"}, {"lang", "ts"}}},
	{"github.com/acme/gone", nil},
	{"github.com/acme/old", nil},
	{"github.com/acme/web", []kv{{"team", "web"}}},
}

func row(full string, id int64, outcome rearm.RepositoryPropertiesOutcomeKind, reason, uri string, pp ...kv) syncRepoJSON {
	r := syncRepoJSON{GithubRepository: full, RepositoryID: id, VcsUri: "github.com/" + full, Properties: []syncPropJSON{}, Outcome: outcome}
	for _, x := range pp {
		r.Properties = append(r.Properties, syncPropJSON{Key: x.k, Value: x.v})
	}
	if reason != "" {
		r.Reason = &reason
	}
	if uri != "" {
		r.RepositoryUri = &uri
	}
	return r
}

func defaultDoc() syncJSON {
	return syncJSON{
		GithubOrg: "acme", ObservedAt: syncTestObservedAt, IncludeKeys: []string{}, Result: syncResultOK,
		Counts:      syncCounts{Read: 4, Changed: 2, Unchanged: 1, SkippedNotRegistered: 1},
		ClearedSets: 1, OrganizationSets: 50, GithubOrgSets: 50,
		Repositories: []syncRepoJSON{
			row("acme/api", 101, kChanged, "", "github.com/acme/api", kv{"team", "core"}, kv{"lang", "java"}, kv{"lang", "ts"}),
			row("acme/gone", 104, kChanged, "", "github.com/acme/gone"),
			row("acme/old", 103, kSkipped, "", ""),
			row("acme/web", 102, kUnchanged, "", "github.com/acme/web", kv{"team", "web"}),
		},
		UnlistedVcsUris: []string{}, OtherUnlistedVcsUris: []string{},
	}
}

const defaultSummary = "acme: 4 repositories read; 2 changed, 1 unchanged, 1 not registered in ReARM, 0 refused, 1 cleared"

// T-417
func TestSyncRealRunDefaultWorld(t *testing.T) {
	gh, rf := defaultWorld(t)
	out := runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 0 {
		t.Fatalf("%s", out)
	}
	compareBatches(t, rf.recorded(), []recordedBatch{
		wantBatch(true, false, false, nil, defaultEntries...),
		wantBatch(true, true, false, nil),
		wantBatch(false, false, false, nil, defaultEntries...),
	})
	compareDoc(t, out.doc(t), defaultDoc())
	compareLines(t, out.lines(), []string{p(defaultSummary)})
	if out.clockReads != 1 || !out.readBefore {
		t.Fatalf("clock read %d times, before the first request %v", out.clockReads, out.readBefore)
	}
	if !strings.HasSuffix(out.stdout, "}\n") || strings.Count(out.stdout, "\n}\n") != 1 {
		t.Fatalf("stdout is not one document and one newline: %q", out.stdout)
	}
	// one-field cell: a document with another clearedSets differs
	other := defaultDoc()
	other.ClearedSets = 0
	if reflect.DeepEqual(out.doc(t), other) {
		t.Fatal("the compare does not see clearedSets")
	}
}

// T-418
func TestSyncEmptyRead(t *testing.T) {
	gh := newFakeGitHub(t, ghAnswer{body: "[]"})
	rf := newFakeReARM()
	rf.listing = []string{"github.com/acme/x"}
	out := runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 0 {
		t.Fatalf("%s", out)
	}
	compareBatches(t, rf.recorded(), []recordedBatch{wantBatch(true, true, false, nil)})
	if raw := rf.raw[0]; !strings.Contains(raw, `"entries":[]`) {
		t.Fatalf("entries not sent as []: %s", raw)
	}
	compareDoc(t, out.doc(t), syncJSON{GithubOrg: "acme", ObservedAt: syncTestObservedAt, IncludeKeys: []string{}, Result: syncResultOK,
		OrganizationSets: 50, GithubOrgSets: 50, Repositories: []syncRepoJSON{}, UnlistedVcsUris: []string{"github.com/acme/x"}, OtherUnlistedVcsUris: []string{}})
	compareLines(t, out.lines(), []string{
		p("GitHub returned no repository for acme"),
		p("acme: 0 repositories read; 0 changed, 0 unchanged, 0 not registered in ReARM, 0 refused, 0 cleared"),
		p("1 repositories hold an ORG_SYNC set in ReARM and were not in the read (deleted, renamed, transferred or not visible to the token); they are left as they are:"),
		p("not in the read: github.com/acme/x"),
	})
}

// numberedWorld: n repositories acme/r000.. (ids 1000+i), pages of 100 on the fake GitHub; propsFor
// gives each one's properties (nil: team=t).
func numberedWorld(t *testing.T, n int, propsFor func(i int) []ghProp) (*fakeGitHub, *fakeReARM) {
	var repos []map[string]any
	for i := 0; i < n; i++ {
		ps := []ghProp{{"team", "t"}}
		if propsFor != nil {
			ps = propsFor(i)
		}
		repos = append(repos, ghRepoJSON(int64(1000+i), numberedName(i), ps...))
	}
	var pages []ghAnswer
	for start := 0; start < len(repos) || start == 0; start += 100 {
		end := start + 100
		if end > len(repos) {
			end = len(repos)
		}
		pages = append(pages, ghAnswer{body: ghPageBody(t, repos[start:end]...)})
		if end == len(repos) {
			break
		}
	}
	return newFakeGitHub(t, pages...), newFakeReARM()
}

func numberedName(i int) string { return fmt.Sprintf("acme/r%03d", i) }
func numberedUri(i int) string  { return "github.com/" + numberedName(i) }

func numberedEntries(from, to int, propsFor func(i int) []kv) []wantEntry {
	var out []wantEntry
	for i := from; i < to; i++ {
		ps := []kv{{"team", "t"}}
		if propsFor != nil {
			ps = propsFor(i)
		}
		out = append(out, wantEntry{numberedUri(i), ps})
	}
	return out
}

func repeatDuration(d time.Duration, n int) []time.Duration {
	var out []time.Duration
	for i := 0; i < n; i++ {
		out = append(out, d)
	}
	return out
}

// T-419
func TestSyncPagesAndLeftovers(t *testing.T) {
	setup := func(u2OnPage2 bool) (*fakeGitHub, *fakeReARM) {
		gh, rf := numberedWorld(t, 120, nil)
		for i := 0; i < 118; i++ {
			rf.repos[numberedUri(i)] = stored{outcome: kUnchanged, uri: numberedUri(i)}
			if !(u2OnPage2 && i == 60) {
				rf.listing = append(rf.listing, numberedUri(i))
			}
		}
		if u2OnPage2 {
			rf.repos[numberedUri(60)] = stored{outcome: kUnchanged, uri: "github.com/acme/u2"}
		}
		rf.listing = append(rf.listing, "github.com/acme/u1", "github.com/acme/u2", "github.com/acme/u3")
		return gh, rf
	}
	gh, rf := setup(false)
	out := runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 0 {
		t.Fatalf("%s", out)
	}
	p1, p2, p3 := numberedEntries(0, 50, nil), numberedEntries(50, 100, nil), numberedEntries(100, 120, nil)
	compareBatches(t, rf.recorded(), []recordedBatch{
		wantBatch(true, false, false, nil, p1...), wantBatch(true, false, false, nil, p2...), wantBatch(true, false, false, nil, p3...),
		wantBatch(true, true, false, nil),
		wantBatch(false, false, false, nil, p1...), wantBatch(false, false, false, nil, p2...), wantBatch(false, false, false, nil, p3...),
	})
	if d := out.doc(t); !reflect.DeepEqual(d.UnlistedVcsUris, []string{"github.com/acme/u1", "github.com/acme/u2", "github.com/acme/u3"}) {
		t.Fatalf("leftovers %q", d.UnlistedVcsUris)
	}
	lines := out.lines()
	compareLines(t, lines[len(lines)-4:], []string{
		p("3 repositories hold an ORG_SYNC set in ReARM and were not in the read (deleted, renamed, transferred or not visible to the token); they are left as they are:"),
		p("not in the read: github.com/acme/u1"), p("not in the read: github.com/acme/u2"), p("not in the read: github.com/acme/u3"),
	})
	if !reflect.DeepEqual(out.sleeps, repeatDuration(350*time.Millisecond, 6)) {
		t.Fatalf("sleeps %v", out.sleeps)
	}

	// one-field cell: u2 is the repositoryUri of a page-2 outcome
	gh, rf = setup(true)
	out = runSync(t, syncTestOpts(gh), gh, rf)
	if d := out.doc(t); out.exit != 0 || !reflect.DeepEqual(d.UnlistedVcsUris, []string{"github.com/acme/u1", "github.com/acme/u3"}) {
		t.Fatalf("leftovers %q\n%s", d.UnlistedVcsUris, out)
	}
}

// guardWorld: 103 repositories, pages 50, 50, 3; the empty ones are answered CHANGED and counted as
// clears: indexes 0-3, 50-53 and 100-102 (4, 4, 3), organizationSets 100.
func guardWorld(t *testing.T, empty func(i int) bool) (*fakeGitHub, *fakeReARM, []string) {
	if empty == nil {
		empty = func(i int) bool { return i <= 3 || (i >= 50 && i <= 53) || i >= 100 }
	}
	gh, rf := numberedWorld(t, 103, func(i int) []ghProp {
		if empty(i) {
			return []ghProp{}
		}
		return []ghProp{{"team", "t"}}
	})
	rf.orgSets = 100
	var cleared []string
	for i := 0; i < 103; i++ {
		if empty(i) {
			rf.repos[numberedUri(i)] = stored{outcome: kChanged, uri: numberedUri(i), cleared: true}
			cleared = append(cleared, numberedName(i))
		} else {
			rf.repos[numberedUri(i)] = stored{outcome: kUnchanged, uri: numberedUri(i)}
		}
		rf.listing = append(rf.listing, numberedUri(i))
	}
	return gh, rf, cleared
}

func guardEntries(empty func(int) bool) func(i int) []kv {
	return func(i int) []kv {
		if empty(i) {
			return nil
		}
		return []kv{{"team", "t"}}
	}
}

// T-420
func TestSyncGuardOnTheTotal(t *testing.T) {
	gh, rf, cleared := guardWorld(t, nil)
	out := runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 2 {
		t.Fatalf("%s", out)
	}
	for _, c := range rf.recorded() {
		if !*c.DryRun {
			t.Fatal("a real call was sent")
		}
	}
	if len(rf.recorded()) != 4 {
		t.Fatalf("%d calls", len(rf.recorded()))
	}
	d := out.doc(t)
	guard := "this run would clear 11 of the 100 ORG_SYNC sets under github.com/acme/ (more than 10, or more than 20%); nothing was sent; pass --allow-mass-clear to clear them"
	want := syncJSON{GithubOrg: "acme", ObservedAt: syncTestObservedAt, IncludeKeys: []string{}, Result: syncResultMassClearRefused,
		Error: &guard, Counts: syncCounts{Read: 103, Changed: 11, Unchanged: 92}, ClearedSets: 11, OrganizationSets: 100, GithubOrgSets: 100,
		MassClearExceeded: true, UnlistedVcsUris: []string{}, OtherUnlistedVcsUris: []string{}}
	for i := 0; i < 103; i++ {
		if i <= 3 || (i >= 50 && i <= 53) || i >= 100 {
			want.Repositories = append(want.Repositories, row(numberedName(i), int64(1000+i), kChanged, "", numberedUri(i)))
		} else {
			want.Repositories = append(want.Repositories, row(numberedName(i), int64(1000+i), kUnchanged, "", numberedUri(i), kv{"team", "t"}))
		}
	}
	compareDoc(t, d, want)
	wantLines := []string{p(guard)}
	for _, n := range sortedCopy(cleared) {
		wantLines = append(wantLines, p("would clear "+n))
	}
	wantLines = append(wantLines, p("dry run: acme: 103 repositories read; 11 changed, 92 unchanged, 0 not registered in ReARM, 0 refused, 11 cleared"))
	compareLines(t, out.lines(), wantLines)

	// one-field cell: 4, 3, 3 (total 10) runs the real calls
	ten := func(i int) bool { return i <= 3 || (i >= 50 && i <= 52) || i >= 100 }
	gh, rf, _ = guardWorld(t, ten)
	out = runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 0 || len(rf.recorded()) != 7 {
		t.Fatalf("total 10 refused: %s", out)
	}
}

// singlePageGuard: sets organizationSets and cleared repositories in one page.
func singlePageGuard(t *testing.T, sets, cleared int) syncOutcome {
	gh, rf := numberedWorld(t, cleared+1, func(i int) []ghProp {
		if i < cleared {
			return []ghProp{}
		}
		return []ghProp{{"team", "t"}}
	})
	rf.orgSets = sets
	for i := 0; i < cleared; i++ {
		rf.repos[numberedUri(i)] = stored{outcome: kChanged, uri: numberedUri(i), cleared: true}
	}
	return runSync(t, syncTestOpts(gh), gh, rf)
}

// T-421
func TestSyncGuardBoundary(t *testing.T) {
	cases := []struct{ sets, cleared, exit int }{{40, 8, 0}, {40, 9, 2}, {4, 1, 2}, {5, 1, 0}}
	for _, c := range cases {
		out := singlePageGuard(t, c.sets, c.cleared)
		real := 0
		for _, call := range out.rf.recorded() {
			if !*call.DryRun {
				real++
			}
		}
		if out.exit != c.exit || (c.exit == 0) != (real == 1) {
			t.Errorf("%d of %d: exit %d, %d real calls", c.cleared, c.sets, out.exit, real)
		}
	}
}

// T-422
func TestSyncAllowMassClear(t *testing.T) {
	gh, rf, _ := guardWorld(t, nil)
	o := syncTestOpts(gh)
	o.AllowMassClear = true
	out := runSync(t, o, gh, rf)
	if out.exit != 0 {
		t.Fatalf("%s", out)
	}
	empty := func(i int) bool { return i <= 3 || (i >= 50 && i <= 53) || i >= 100 }
	pe := guardEntries(empty)
	p1, p2, p3 := numberedEntries(0, 50, pe), numberedEntries(50, 100, pe), numberedEntries(100, 103, pe)
	compareBatches(t, rf.recorded(), []recordedBatch{
		wantBatch(true, false, false, nil, p1...), wantBatch(true, false, false, nil, p2...), wantBatch(true, false, false, nil, p3...),
		wantBatch(true, true, false, nil),
		wantBatch(false, false, true, nil, p1...), wantBatch(false, false, true, nil, p2...), wantBatch(false, false, true, nil, p3...),
	})
	if d := out.doc(t); !d.MassClearExceeded || !d.AllowMassClear || d.Result != syncResultOK || d.ClearedSets != 11 {
		t.Fatalf("%s", out)
	}
}

const massClearMessage = "setRepositoryPropertiesBatch: this call would clear 11 of the organization's 50 ORG_SYNC sets; more than 10, or more than 20%, needs allowMassClear"

// realFailWorld: 120 repositories, 2 clears per page of 100 sets; real call k fails with err.
func realFailWorld(t *testing.T, failCall int, err error) syncOutcome {
	empty := func(i int) bool { return i%50 < 2 }
	gh, rf := numberedWorld(t, 120, func(i int) []ghProp {
		if empty(i) {
			return []ghProp{}
		}
		return []ghProp{{"team", "t"}}
	})
	rf.orgSets = 100
	for i := 0; i < 120; i++ {
		rf.repos[numberedUri(i)] = stored{outcome: kUnchanged, uri: numberedUri(i)}
		if empty(i) {
			rf.repos[numberedUri(i)] = stored{outcome: kChanged, uri: numberedUri(i), cleared: true}
		}
	}
	rf.override = func(n int, in recordedBatch) (*batchResult, error, bool) {
		if n == failCall {
			return nil, err, true
		}
		return nil, nil, false
	}
	return runSync(t, syncTestOpts(gh), gh, rf)
}

// T-423, CPROP-59: a GraphQL error on the last real page: that page may or may not have been
// written, the pages before it were
func TestSyncRealPageFailure(t *testing.T) {
	out := realFailWorld(t, 6, rearm.GraphQLErrors{{Message: massClearMessage}})
	if out.exit != 1 || len(out.rf.recorded()) != 7 {
		t.Fatalf("%s", out)
	}
	d := out.doc(t)
	fail := "page 3 of 3 failed: " + massClearMessage + "; it may or may not have been written; pages 1 to 2 were written; running again is safe"
	if d.Result != syncResultFailed || d.Error == nil || *d.Error != fail {
		t.Fatalf("%s", out)
	}
	if d.Counts != (syncCounts{Read: 120, Changed: 4, Unchanged: 96, Unknown: 20}) || d.ClearedSets != 4 || d.ClearedSetsUnknown != 2 {
		t.Fatalf("counts %+v cleared %d unknown %d", d.Counts, d.ClearedSets, d.ClearedSetsUnknown)
	}
	for i, r := range d.Repositories {
		if (i >= 100) != (r.Outcome == outcomeUnknown) || r.RepositoryUri == nil || *r.RepositoryUri != numberedUri(i) {
			t.Fatalf("repository %d: %+v", i, r)
		}
	}
	compareLines(t, out.lines(), []string{p(fail),
		p("acme: 120 repositories read; 4 changed, 96 unchanged, 0 not registered in ReARM, 0 refused, 4 cleared, 20 may or may not have been written, 2 more may or may not have been cleared")})
}

// T-424, CPROP-59: the first real page fails after it was sent (the fake recorded it): it may or
// may not have been written, only pages 2 and 3 were not sent
func TestSyncFirstRealPageFails(t *testing.T) {
	out := realFailWorld(t, 4, errors.New(`Post "http://rearm/api/programmatic/graphql": connection reset by peer`))
	d := out.doc(t)
	fail := `page 1 of 3 failed: Post "http://rearm/api/programmatic/graphql": connection reset by peer; it may or may not have been written; pages 2 to 3 were not sent; running again is safe`
	if out.exit != 1 || d.Error == nil || *d.Error != fail || out.lines()[0] != p(fail) {
		t.Fatalf("%s", out)
	}
	if calls := out.rf.recorded(); len(calls) != 5 || *calls[4].DryRun {
		t.Fatalf("the first real page was not sent once: %d calls", len(calls))
	}
	if d.Counts != (syncCounts{Read: 120, Unknown: 50, NotSent: 70}) || d.ClearedSets != 0 || d.ClearedSetsUnknown != 2 {
		t.Fatalf("counts %+v cleared %d unknown %d", d.Counts, d.ClearedSets, d.ClearedSetsUnknown)
	}
	for i, r := range d.Repositories {
		want := outcomeNotSent
		if i < 50 {
			want = outcomeUnknown
		}
		if r.Outcome != want || r.RepositoryUri == nil || *r.RepositoryUri != numberedUri(i) {
			t.Fatalf("repository %d: %+v", i, r)
		}
	}
	compareLines(t, out.lines(), []string{p(fail),
		p("acme: 120 repositories read; 0 changed, 0 unchanged, 0 not registered in ReARM, 0 refused, 0 cleared, 50 may or may not have been written, 2 more may or may not have been cleared, 70 not sent")})
}

// CPROP-59: every failure of a sent real page reads the same, whatever the page and the failure
func TestSyncSentPageFailureClass(t *testing.T) {
	reset := errors.New("connection reset by peer")
	cases := []struct {
		name     string
		failCall int
		err      error
		override bool // the answer arrives but its outcomes do not match
		msg      string
		tail     string
		counts   syncCounts
		cleared  int
		unknownC int
	}{
		{"middle page, 503", 5, &rearm.StatusError{StatusCode: 503}, false, (&rearm.StatusError{StatusCode: 503}).Error(),
			"; pages 1 to 1 were written; pages 3 to 3 were not sent", syncCounts{Read: 120, Changed: 2, Unchanged: 48, Unknown: 50, NotSent: 20}, 2, 2},
		{"first page, deadline", 4, context.DeadlineExceeded, false, "context deadline exceeded",
			"; pages 2 to 3 were not sent", syncCounts{Read: 120, Unknown: 50, NotSent: 70}, 0, 2},
		{"first page, 429 after three waits", -1, &rearm.StatusError{StatusCode: 429, RetryAfter: time.Second}, false, (&rearm.StatusError{StatusCode: 429, RetryAfter: time.Second}).Error(),
			"; pages 2 to 3 were not sent", syncCounts{Read: 120, Unknown: 50, NotSent: 70}, 0, 2},
		{"last page, outcomes do not match", 6, nil, true, "the answer's outcomes do not match the entries sent",
			"; pages 1 to 2 were written", syncCounts{Read: 120, Changed: 4, Unchanged: 96, Unknown: 20}, 4, 2},
		{"middle page, reset", 5, reset, false, "connection reset by peer",
			"; pages 1 to 1 were written; pages 3 to 3 were not sent", syncCounts{Read: 120, Changed: 2, Unchanged: 48, Unknown: 50, NotSent: 20}, 2, 2},
	}
	for _, c := range cases {
		var out syncOutcome
		switch {
		case c.override:
			empty := func(i int) bool { return i%50 < 2 }
			gh, rf := numberedWorld(t, 120, func(i int) []ghProp {
				if empty(i) {
					return []ghProp{}
				}
				return []ghProp{{"team", "t"}}
			})
			rf.orgSets = 100
			for i := 0; i < 120; i++ {
				rf.repos[numberedUri(i)] = stored{outcome: kUnchanged, uri: numberedUri(i)}
				if empty(i) {
					rf.repos[numberedUri(i)] = stored{outcome: kChanged, uri: numberedUri(i), cleared: true}
				}
			}
			rf.override = func(n int, in recordedBatch) (*batchResult, error, bool) {
				if n == c.failCall {
					res := rf.answer(in)
					res.Outcomes = res.Outcomes[1:]
					return res, nil, true
				}
				return nil, nil, false
			}
			out = runSync(t, syncTestOpts(gh), gh, rf)
		case c.failCall < 0:
			empty := func(i int) bool { return i%50 < 2 }
			gh, rf := numberedWorld(t, 120, func(i int) []ghProp {
				if empty(i) {
					return []ghProp{}
				}
				return []ghProp{{"team", "t"}}
			})
			rf.orgSets = 100
			for i := 0; i < 120; i++ {
				rf.repos[numberedUri(i)] = stored{outcome: kUnchanged, uri: numberedUri(i)}
				if empty(i) {
					rf.repos[numberedUri(i)] = stored{outcome: kChanged, uri: numberedUri(i), cleared: true}
				}
			}
			rf.override = func(n int, in recordedBatch) (*batchResult, error, bool) {
				if n >= 4 {
					return nil, c.err, true
				}
				return nil, nil, false
			}
			out = runSync(t, syncTestOpts(gh), gh, rf)
		default:
			out = realFailWorld(t, c.failCall, c.err)
		}
		d := out.doc(t)
		fail := fmt.Sprintf("page %d of 3 failed: %s; it may or may not have been written%s; running again is safe", syncFailPage(c.failCall), c.msg, c.tail)
		if out.exit != 1 || d.Result != syncResultFailed || d.Error == nil || *d.Error != fail || out.lines()[len(out.lines())-2] != p(fail) {
			t.Errorf("%s: want %q\n%s", c.name, fail, out)
			continue
		}
		if d.Counts != c.counts || d.ClearedSets != c.cleared || d.ClearedSetsUnknown != c.unknownC {
			t.Errorf("%s: counts %+v cleared %d unknown %d", c.name, d.Counts, d.ClearedSets, d.ClearedSetsUnknown)
		}
	}
}

func syncFailPage(failCall int) int {
	if failCall < 0 {
		return 1
	}
	return failCall - 3
}

// T-425
func TestSyncRateLimitFromReARM(t *testing.T) {
	rate := func(after time.Duration) error { return &rearm.StatusError{StatusCode: 429, RetryAfter: after} }
	// 429 on the dry run of page 2 with RetryAfter 7 s, then success
	gh, rf := numberedWorld(t, 60, nil)
	rf.override = func(n int, in recordedBatch) (*batchResult, error, bool) {
		if n == 1 {
			return nil, rate(7 * time.Second), true
		}
		return nil, nil, false
	}
	out := runSync(t, syncTestOpts(gh), gh, rf)
	calls := rf.recorded()
	if out.exit != 0 || !reflect.DeepEqual(calls[1], calls[2]) || len(calls[1].Entries) != 10 {
		t.Fatalf("%s", out)
	}
	wantSleeps := []time.Duration{350 * time.Millisecond, 7 * time.Second, 350 * time.Millisecond, 350 * time.Millisecond, 350 * time.Millisecond}
	if !reflect.DeepEqual(out.sleeps, wantSleeps) {
		t.Fatalf("sleeps %v", out.sleeps)
	}
	if out.lines()[0] != p("ReARM rate limit on page 2; waiting 7 s (retry 1 of 3)") {
		t.Fatalf("%q", out.lines())
	}

	// a page answering 429 four times: the dry run fails, nothing written
	gh, rf = numberedWorld(t, 3, nil)
	rf.override = func(n int, in recordedBatch) (*batchResult, error, bool) { return nil, rate(time.Second), true }
	out = runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 1 || len(rf.recorded()) != 4 || out.stdout != "" {
		t.Fatalf("%s", out)
	}
	compareLines(t, out.lines(), []string{
		p("ReARM rate limit on page 1; waiting 1 s (retry 1 of 3)"),
		p("ReARM rate limit on page 1; waiting 1 s (retry 2 of 3)"),
		p("ReARM rate limit on page 1; waiting 1 s (retry 3 of 3)"),
		p("the dry run of page 1 of 1 failed: " + rate(time.Second).Error() + "; nothing was sent"),
	})

	// RetryAfter 0 waits 30 s; 500 s waits 120 s
	for _, c := range []struct{ after, want time.Duration }{{0, 30 * time.Second}, {500 * time.Second, 120 * time.Second}} {
		gh, rf = numberedWorld(t, 3, nil)
		rf.override = func(n int, in recordedBatch) (*batchResult, error, bool) {
			if n == 0 {
				return nil, rate(c.after), true
			}
			return nil, nil, false
		}
		out = runSync(t, syncTestOpts(gh), gh, rf)
		if out.exit != 0 || out.sleeps[0] != c.want || out.lines()[0] != p(fmt.Sprintf("ReARM rate limit on page 1; waiting %d s (retry 1 of 3)", int(c.want.Seconds()))) {
			t.Fatalf("RetryAfter %v: %v\n%s", c.after, out.sleeps, out)
		}
	}
}

// T-426
func TestSyncDryRun(t *testing.T) {
	onlyDry := func(rf *fakeReARM) bool {
		for _, c := range rf.recorded() {
			if !*c.DryRun {
				return false
			}
		}
		return true
	}
	gh, rf := defaultWorld(t)
	o := syncTestOpts(gh)
	o.DryRun = true
	out := runSync(t, o, gh, rf)
	want := defaultDoc()
	want.DryRun = true
	if out.exit != 0 || !onlyDry(rf) || len(rf.recorded()) != 2 {
		t.Fatalf("%s", out)
	}
	compareDoc(t, out.doc(t), want)
	compareLines(t, out.lines(), []string{p("dry run: " + defaultSummary)})

	gh, rf, _ = guardWorld(t, nil)
	o = syncTestOpts(gh)
	o.DryRun = true
	out = runSync(t, o, gh, rf)
	if out.exit != 2 || !onlyDry(rf) || !out.doc(t).DryRun || out.doc(t).Result != syncResultMassClearRefused {
		t.Fatalf("%s", out)
	}

	gh, rf = defaultWorld(t)
	rf.repos["github.com/acme/web"] = stored{outcome: kRefused, reason: "properties[0]: the value is longer than 256 characters"}
	o = syncTestOpts(gh)
	o.DryRun = true
	out = runSync(t, o, gh, rf)
	if out.exit != 1 || !onlyDry(rf) || out.doc(t).Result != syncResultRefusedEntries {
		t.Fatalf("%s", out)
	}
}

// T-427
func TestSyncRefusedEntry(t *testing.T) {
	gh := newFakeGitHub(t, ghAnswer{body: ghPageBody(t, ghRepoJSON(1, "acme/api", ghProp{"team", "x"}), ghRepoJSON(2, "acme/b", ghProp{"team", "y"}), ghRepoJSON(3, "acme/c"))})
	rf := newFakeReARM()
	reason := "properties[0]: the value is longer than 256 characters"
	rf.repos["github.com/acme/api"] = stored{outcome: kRefused, reason: reason}
	rf.repos["github.com/acme/b"] = stored{outcome: kChanged, uri: "github.com/acme/b"}
	rf.repos["github.com/acme/c"] = stored{outcome: kUnchanged, uri: "github.com/acme/c"}
	out := runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 1 {
		t.Fatalf("%s", out)
	}
	compareDoc(t, out.doc(t), syncJSON{GithubOrg: "acme", ObservedAt: syncTestObservedAt, IncludeKeys: []string{}, Result: syncResultRefusedEntries,
		Counts: syncCounts{Read: 3, Changed: 1, Unchanged: 1, Refused: 1}, OrganizationSets: 50, GithubOrgSets: 50,
		Repositories: []syncRepoJSON{
			row("acme/api", 1, kRefused, reason, "", kv{"team", "x"}),
			row("acme/b", 2, kChanged, "", "github.com/acme/b", kv{"team", "y"}),
			row("acme/c", 3, kUnchanged, "", "github.com/acme/c"),
		}, UnlistedVcsUris: []string{}, OtherUnlistedVcsUris: []string{}})
	compareLines(t, out.lines(), []string{
		p("acme: 3 repositories read; 1 changed, 1 unchanged, 0 not registered in ReARM, 1 refused, 0 cleared"),
		p("refused acme/api: " + reason),
	})
	if calls := rf.recorded(); len(calls) != 3 || len(calls[2].Entries) != 3 || *calls[2].DryRun {
		t.Fatal("the real call does not carry the three entries")
	}
}

// T-428
func TestSyncHostileValues(t *testing.T) {
	values := []string{"REFUSED", "CHANGED", "null", "true", "ORG_SYNC", "NOT_SENT", `"x" --`, "${GITHUB_TOKEN}", "<b>x</b>",
		"a\u001bb", "caf\u00e9", strings.Repeat("v", 300)}
	var ps []ghProp
	var want []kv
	for _, v := range values {
		ps = append(ps, ghProp{"k", v})
		want = append(want, kv{"k", v})
	}
	long := strings.Repeat("K", 80)
	ps = append(ps, ghProp{"bad key", "1"}, ghProp{long, "2"}, ghProp{"nullkey", nil})
	want = append(want, kv{"bad key", "1"}, kv{long, "2"})
	gh := newFakeGitHub(t, ghAnswer{body: ghPageBody(t, ghRepoJSON(1, "acme/x", ps...))})
	rf := newFakeReARM()
	rf.repos["github.com/acme/x"] = stored{outcome: kRefused, reason: "properties[9]: \u001b[31mbad\u00e9"}
	out := runSync(t, syncTestOpts(gh), gh, rf)
	compareBatches(t, rf.recorded()[:1], []recordedBatch{wantBatch(true, false, false, nil, wantEntry{"github.com/acme/x", want})})
	d := out.doc(t)
	var got []kv
	for _, pp := range d.Repositories[0].Properties {
		got = append(got, kv{pp.Key, pp.Value})
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON properties %q", got)
	}
	for _, b := range []byte(out.stdout + out.stderr) {
		if b != '\n' && (b < 0x20 || b > 0x7e) {
			t.Fatalf("byte %#x in the output", b)
		}
	}
	// one-field cell: the string "null" is an entry, a JSON null is none
	if want[2] != (kv{"k", "null"}) || len(want) != len(values)+2 {
		t.Fatal("the string null and a JSON null are not told apart")
	}
}

// T-429
func TestSyncIncludeKeyFilter(t *testing.T) {
	gh, rf := defaultWorld(t)
	o := syncTestOpts(gh)
	o.IncludeKeys = []string{"team", "tier*"}
	out := runSync(t, o, gh, rf)
	if out.exit != 2 || len(rf.recorded()) != 0 || out.stdout != "" {
		t.Fatalf("%s", out)
	}
	compareLines(t, out.lines(), []string{p(`--include-key "tier*" matches no property of the read; nothing was sent (with --allow-mass-clear it is sent anyway)`)})

	gh, rf = defaultWorld(t)
	o.AllowMassClear = true
	o.GithubAPIURL = gh.srv.URL
	out = runSync(t, o, gh, rf)
	if out.exit != 0 {
		t.Fatalf("%s", out)
	}
	compareBatches(t, rf.recorded()[:1], []recordedBatch{wantBatch(true, false, false, nil,
		wantEntry{"github.com/acme/api", []kv{{"team", "core"}}}, wantEntry{"github.com/acme/gone", nil},
		wantEntry{"github.com/acme/old", nil}, wantEntry{"github.com/acme/web", []kv{{"team", "web"}}})})

	gh, rf = defaultWorld(t)
	o = syncTestOpts(gh)
	o.IncludeKeys = []string{"*"}
	out = runSync(t, o, gh, rf)
	if out.exit != 0 {
		t.Fatalf("%s", out)
	}
	compareBatches(t, rf.recorded()[:1], []recordedBatch{wantBatch(true, false, false, nil, defaultEntries...)})
}

// listingWorld: the default world whose listing holds the given stored uris (byte order).
func listingWorld(t *testing.T, listing []string) (*fakeGitHub, *fakeReARM) {
	gh, rf := defaultWorld(t)
	rf.listing = listing
	return gh, rf
}

func listFail(n int, msg string) string {
	return p(fmt.Sprintf("listing the repositories not in the read failed on call %d: %s; nothing was sent", n, msg))
}

func assertNoRealCall(t *testing.T, name string, out syncOutcome) {
	t.Helper()
	for _, c := range out.rf.recorded() {
		if !*c.DryRun {
			t.Fatalf("%s: a real call was sent", name)
		}
	}
}

// T-436
func TestSyncListingPassAcrossTheCap(t *testing.T) {
	var listing, want []string
	for i := 0; i < 2500; i++ {
		listing = append(listing, fmt.Sprintf("github.com/acme/s%04d", i))
	}
	gh, rf := listingWorld(t, listing)
	// 60 of them named by the read: the dry run of api answers one of them as its repositoryUri, and
	// so on; here api, gone and web answer s0000, s1000, s2000 and 57 more come from extra repos
	named := map[string]bool{}
	var extra []map[string]any
	for i := 0; i < 57; i++ {
		name := fmt.Sprintf("acme/x%02d", i)
		uri := fmt.Sprintf("github.com/acme/s%04d", i*40+1)
		rf.repos["github.com/"+name] = stored{outcome: kUnchanged, uri: uri}
		named[uri] = true
		extra = append(extra, ghRepoJSON(int64(500+i), name, ghProp{"team", "t"}))
	}
	for i, n := range []string{"api", "gone", "web"} {
		uri := fmt.Sprintf("github.com/acme/s%04d", i*1000)
		s := rf.repos["github.com/acme/"+n]
		s.uri = uri
		rf.repos["github.com/acme/"+n] = s
		named[uri] = true
	}
	gh.pages = append(gh.pages, ghAnswer{body: ghPageBody(t, extra...)})
	for _, u := range listing {
		if !named[u] {
			want = append(want, u)
		}
	}
	out := runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 0 || len(want) != 2440 {
		t.Fatalf("%d %s", len(want), out.stderr)
	}
	var listingCalls []recordedBatch
	for _, c := range rf.recorded() {
		if *c.Complete {
			listingCalls = append(listingCalls, c)
		}
	}
	if len(listingCalls) != 3 || listingCalls[0].UnlistedAfter != nil || *listingCalls[1].UnlistedAfter != listing[999] || *listingCalls[2].UnlistedAfter != listing[1999] {
		t.Fatalf("listing calls %d", len(listingCalls))
	}
	if got := out.doc(t).UnlistedVcsUris; !reflect.DeepEqual(got, want) {
		t.Fatalf("leftovers %d", len(got))
	}

	// one-field cell: the third answer says more with an empty list
	gh, rf = listingWorld(t, listing)
	rf.override = func(n int, in recordedBatch) (*batchResult, error, bool) {
		if *in.Complete && in.UnlistedAfter != nil && *in.UnlistedAfter == listing[1999] {
			res := rf.answer(in)
			res.UnlistedVcsUris, res.UnlistedMore = []string{}, true
			return res, nil, true
		}
		return nil, nil, false
	}
	out = runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 1 || out.stdout != "" {
		t.Fatalf("%s", out)
	}
	compareLines(t, out.lines(), []string{listFail(3, "the cursor did not advance")})
	assertNoRealCall(t, "empty more", out)
}

// T-437 and T-443
func TestSyncListingPassFailures(t *testing.T) {
	cases := []struct {
		name     string
		override func(rf *fakeReARM) func(n int, in recordedBatch) (*batchResult, error, bool)
		line     string
	}{
		{"second answer before the cursor", func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				if !*in.Complete {
					return nil, nil, false
				}
				res := rf.answer(in)
				if in.UnlistedAfter == nil {
					res.UnlistedVcsUris, res.UnlistedMore = []string{"github.com/acme/m"}, true
				} else {
					res.UnlistedVcsUris = []string{"github.com/acme/a", "github.com/acme/b"}
				}
				return res, nil, true
			}
		}, listFail(2, "the cursor did not advance")},
		{"1001 calls", func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			k := 0
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				if !*in.Complete {
					return nil, nil, false
				}
				k++
				res := rf.answer(in)
				res.UnlistedVcsUris, res.UnlistedMore = []string{fmt.Sprintf("github.com/acme/u%05d", k)}, true
				return res, nil, true
			}
		}, listFail(1001, "more than 1000 listing calls")},
		{"refused", func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				if *in.Complete {
					return nil, rearm.GraphQLErrors{{Message: "unlistedAfter: longer than 512 characters"}}, true
				}
				return nil, nil, false
			}
		}, listFail(1, "unlistedAfter: longer than 512 characters")},
		{"out of order", func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				if !*in.Complete {
					return nil, nil, false
				}
				res := rf.answer(in)
				res.UnlistedVcsUris = []string{"github.com/acme/b", "github.com/acme/a"}
				return res, nil, true
			}
		}, listFail(1, "the answer is not in byte order")},
		{"first equals the cursor", func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				if !*in.Complete {
					return nil, nil, false
				}
				res := rf.answer(in)
				res.UnlistedVcsUris, res.UnlistedMore = []string{"github.com/acme/m"}, in.UnlistedAfter == nil
				return res, nil, true
			}
		}, listFail(2, "the cursor did not advance")},
		// M-34 kill: two equal adjacent uris in one answer are not strictly ascending
		{"duplicate adjacent uris", func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				if !*in.Complete {
					return nil, nil, false
				}
				res := rf.answer(in)
				res.UnlistedVcsUris, res.UnlistedMore = []string{"github.com/acme/a", "github.com/acme/a"}, false
				return res, nil, true
			}
		}, listFail(1, "the answer is not in byte order")},
	}
	for _, c := range cases {
		gh, rf := defaultWorld(t)
		rf.override = c.override(rf)
		out := runSync(t, syncTestOpts(gh), gh, rf)
		if out.exit != 1 || out.stdout != "" || !reflect.DeepEqual(out.lines(), []string{c.line}) {
			t.Errorf("%s: %s", c.name, out)
		}
		assertNoRealCall(t, c.name, out)
	}
}

// T-438
func TestSyncListingInARealRunWithRefusedEntries(t *testing.T) {
	setup := func() (*fakeGitHub, *fakeReARM) {
		gh, rf := defaultWorld(t)
		rf.repos["github.com/acme/web"] = stored{outcome: kRefused, reason: "properties[0]: the value is longer than 256 characters"}
		rf.listing = []string{"github.com/acme/api", "github.com/acme/gone", "github.com/acme/web", "github.com/acme/zzz"}
		return gh, rf
	}
	gh, rf := setup()
	out := runSync(t, syncTestOpts(gh), gh, rf)
	calls := rf.recorded()
	compareBatches(t, calls[2:], []recordedBatch{wantBatch(false, false, false, nil, defaultEntries...)})
	gh, rf = setup()
	o := syncTestOpts(gh)
	o.DryRun = true
	dry := runSync(t, o, gh, rf)
	want := []string{"github.com/acme/web", "github.com/acme/zzz"}
	if out.exit != 1 || !reflect.DeepEqual(out.doc(t).UnlistedVcsUris, want) || !reflect.DeepEqual(dry.doc(t).UnlistedVcsUris, want) {
		t.Fatalf("%s\n%s", out, dry)
	}
}

// T-439
func TestSyncAmbiguousRepository(t *testing.T) {
	gh, rf := defaultWorld(t)
	reason := "vcsUri: more than one repository of this organization matches this uri"
	rf.repos["github.com/acme/old"] = stored{outcome: kRefused, reason: reason}
	out := runSync(t, syncTestOpts(gh), gh, rf)
	d := out.doc(t)
	wantRow := row("acme/old", 103, kRefused, reason, "")
	if out.exit != 1 || !reflect.DeepEqual(d.Repositories[2], wantRow) || len(rf.recorded()) != 3 {
		t.Fatalf("%s", out)
	}
	compareLines(t, out.lines(), []string{
		p("acme: 4 repositories read; 2 changed, 1 unchanged, 0 not registered in ReARM, 1 refused, 1 cleared"),
		p("refused acme/old: " + reason),
	})
}

// T-440
func TestSyncLeftoversAreRawStrings(t *testing.T) {
	gh, rf := listingWorld(t, []string{"github.com/acme/old", "https://github.com/acme/api"})
	rf.repos["github.com/acme/api"] = stored{outcome: kChanged, uri: "https://github.com/acme/api"}
	rf.repos["github.com/acme/gone"] = stored{outcome: kChanged}
	rf.repos["github.com/acme/web"] = stored{outcome: kUnchanged}
	out := runSync(t, syncTestOpts(gh), gh, rf)
	d := out.doc(t)
	if !reflect.DeepEqual(d.UnlistedVcsUris, []string{"github.com/acme/old"}) || *d.Repositories[0].RepositoryUri != "https://github.com/acme/api" {
		t.Fatalf("%s", out)
	}
	// one-field cell: another spelling is a leftover, in the server's order
	rf.listing = []string{"github.com/acme/old", "https://GitHub.com/acme/api"}
	gh.requests = nil
	out = runSync(t, syncTestOpts(gh), gh, rf)
	if d := out.doc(t); !reflect.DeepEqual(d.UnlistedVcsUris, []string{"github.com/acme/old", "https://GitHub.com/acme/api"}) {
		t.Fatalf("%q", d.UnlistedVcsUris)
	}
}

// T-445
func TestSyncTwoRepositoriesResolveToOne(t *testing.T) {
	setup := func(yUri string) (*fakeGitHub, *fakeReARM) {
		repos := []map[string]any{ghRepoJSON(1, "acme/x", ghProp{"team", "a"})}
		for i := 1; i <= 50; i++ {
			repos = append(repos, ghRepoJSON(int64(100+i), fmt.Sprintf("acme/x-a%d", i), ghProp{"team", "a"}))
		}
		repos = append(repos, ghRepoJSON(2, "acme/y", ghProp{"team", "b"}))
		gh := newFakeGitHub(t, ghAnswer{body: ghPageBody(t, repos...)})
		rf := newFakeReARM()
		rf.repos["github.com/acme/x"] = stored{outcome: kChanged, uri: "github.com/acme/x"}
		rf.repos["github.com/acme/y"] = stored{outcome: kChanged, uri: yUri}
		return gh, rf
	}
	gh, rf := setup("github.com/acme/x")
	out := runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 1 || out.stdout != "" || len(rf.recorded()) != 3 {
		t.Fatalf("%s", out)
	}
	assertNoRealCall(t, "D20", out)
	compareLines(t, out.lines(), []string{p("acme/x and acme/y resolve to the same ReARM repository github.com/acme/x; nothing was sent")})

	gh, rf = setup("github.com/acme/y")
	out = runSync(t, syncTestOpts(gh), gh, rf)
	if out.exit != 0 || len(rf.recorded()) != 5 {
		t.Fatalf("%s", out)
	}
}

// T-441
func TestSyncTooManyEntriesHint(t *testing.T) {
	var a, b []string
	for i := 0; i < 100; i++ {
		a = append(a, fmt.Sprintf("a%03d", i))
		b = append(b, fmt.Sprintf("b%03d", i))
	}
	run := func(reason string) syncOutcome {
		gh := newFakeGitHub(t, ghAnswer{body: ghPageBody(t,
			ghRepoJSON(1, "acme/big", ghProp{"s", "v"}, ghProp{"m1", a}, ghProp{"m2", b}),
			ghRepoJSON(2, "acme/c"), ghRepoJSON(3, "acme/d"))})
		rf := newFakeReARM()
		rf.repos["github.com/acme/big"] = stored{outcome: kRefused, reason: reason}
		return runSync(t, syncTestOpts(gh), gh, rf)
	}
	out := run("properties: more than 200 entries")
	entry := out.rf.recorded()[0].Entries[0]
	if len(entry.Properties) != 201 || entry.Properties[0].Key != "s" || entry.Properties[1].Value != "a000" || entry.Properties[200].Value != "b099" {
		t.Fatalf("the entry does not carry 201 properties in read order")
	}
	if out.exit != 1 || out.doc(t).Result != syncResultRefusedEntries || *out.doc(t).Repositories[0].Reason != "properties: more than 200 entries" {
		t.Fatalf("%s", out)
	}
	if l := out.lines(); l[1] != p("refused acme/big: properties: more than 200 entries; send fewer keys with --include-key") {
		t.Fatalf("%q", l)
	}
	out = run("properties[0]: the value is longer than 256 characters")
	if l := out.lines(); l[1] != p("refused acme/big: properties[0]: the value is longer than 256 characters") {
		t.Fatalf("%q", l)
	}
}

// T-430
func TestSyncServerTooOld(t *testing.T) {
	tooOld := p("the ReARM server does not support the org-wide property sync (setRepositoryPropertiesBatch with clearedSets); upgrade ReARM; nothing was sent")
	cases := []struct {
		err  error
		line string
	}{
		{rearm.GraphQLErrors{{Message: "Validation error (FieldUndefined@[setRepositoryPropertiesBatch/clearedSets]) : Field 'clearedSets' in type 'SetRepositoryPropertiesBatchResult' is undefined"}}, tooOld},
		{rearm.GraphQLErrors{{Message: "setRepositoryPropertiesBatch is not available yet"}}, tooOld},
		{rearm.GraphQLErrors{{Message: "setRepositoryPropertiesBatch is not available on the programmatic endpoint"}}, tooOld},
		{rearm.GraphQLErrors{{Message: "Not authorized"}}, p("ReARM answered Not authorized: the credential needs organization-wide write (an ORGANIZATION_RW key, or a FREEFORM or USER key with READ_WRITE or ADMIN on the organization); nothing was sent")},
	}
	for _, c := range cases {
		gh, rf := defaultWorld(t)
		rf.override = func(int, recordedBatch) (*batchResult, error, bool) { return nil, c.err, true }
		out := runSync(t, syncTestOpts(gh), gh, rf)
		if out.exit != 1 || out.stdout != "" || len(rf.recorded()) != 1 || !reflect.DeepEqual(out.lines(), []string{c.line}) {
			t.Errorf("%v: %s", c.err, out)
		}
	}
}

// T-431
func TestSyncContractChecks(t *testing.T) {
	cases := []struct {
		name     string
		n        int
		override func(rf *fakeReARM) func(n int, in recordedBatch) (*batchResult, error, bool)
		line     string
	}{
		{"sets differ between pages", 60, func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				res := rf.answer(in)
				if n == 1 {
					res.OrganizationSets = 49
				}
				return res, nil, true
			}
		}, p("the organization's ORG_SYNC sets changed during the dry run (50, then 49); run again; nothing was sent")},
		{"listing sets differ", 3, func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				res := rf.answer(in)
				if *in.Complete {
					res.OrganizationSets = 49
				}
				return res, nil, true
			}
		}, p("the organization's ORG_SYNC sets changed during the dry run (50, then 49); run again; nothing was sent")},
		{"two outcomes for three", 3, func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				res := rf.answer(in)
				if !*in.Complete {
					res.Outcomes = res.Outcomes[:2]
				}
				return res, nil, true
			}
		}, p("the dry run of page 1 answered outcomes that do not match the entries sent; nothing was sent")},
		{"another vcsUri", 3, func(rf *fakeReARM) func(int, recordedBatch) (*batchResult, error, bool) {
			return func(n int, in recordedBatch) (*batchResult, error, bool) {
				res := rf.answer(in)
				if !*in.Complete {
					res.Outcomes[1].VcsUri = "github.com/acme/other"
				}
				return res, nil, true
			}
		}, p("the dry run of page 1 answered outcomes that do not match the entries sent; nothing was sent")},
	}
	for _, c := range cases {
		gh, rf := numberedWorld(t, c.n, nil)
		rf.override = c.override(rf)
		out := runSync(t, syncTestOpts(gh), gh, rf)
		if out.exit != 1 || out.stdout != "" || !reflect.DeepEqual(out.lines(), []string{c.line}) {
			t.Errorf("%s: %s", c.name, out)
		}
		assertNoRealCall(t, c.name, out)
	}
}

// CPROP-59: the not-in-the-read list keeps only the stored uris under github.com/acme/ (any letter
// case, with or without an http or https scheme); the others go to otherUnlistedVcsUris and leave
// the guard's base
func TestSyncUnlistedScopedToTheGithubOrg(t *testing.T) {
	in := []string{"github.com/acme/u1", "https://GitHub.com/ACME/u2", "http://github.com/acme/u3", "github.com/Acme/u4"}
	out := []string{"github.com/acme-two/x", "github.com/beta/y", "ghe.example.com/acme/z", "git@github.com:acme/u5.git", "github.com/acme", "xgithub.com/acme/u6"}
	listing := sortedCopy(append(append([]string{"github.com/acme/api", "github.com/acme/gone", "github.com/acme/web"}, in...), out...))
	gh, rf := listingWorld(t, listing)
	res := runSync(t, syncTestOpts(gh), gh, rf)
	d := res.doc(t)
	var wantIn, wantOut []string
	for _, u := range listing {
		for _, w := range in {
			if u == w {
				wantIn = append(wantIn, u)
			}
		}
		for _, w := range out {
			if u == w {
				wantOut = append(wantOut, u)
			}
		}
	}
	if res.exit != 0 || !reflect.DeepEqual(d.UnlistedVcsUris, wantIn) || !reflect.DeepEqual(d.OtherUnlistedVcsUris, wantOut) ||
		d.OrganizationSets != 50 || d.GithubOrgSets != 44 {
		t.Fatalf("in %q out %q sets %d/%d\n%s", d.UnlistedVcsUris, d.OtherUnlistedVcsUris, d.GithubOrgSets, d.OrganizationSets, res)
	}
	lines := res.lines()
	want := []string{p("4 repositories hold an ORG_SYNC set in ReARM and were not in the read (deleted, renamed, transferred or not visible to the token); they are left as they are:")}
	for _, u := range wantIn {
		want = append(want, p("not in the read: "+u))
	}
	want = append(want, p("6 more repositories hold an ORG_SYNC set in ReARM under another host or GitHub organization than github.com/acme/; they are left to that organization's job and listed in otherUnlistedVcsUris"))
	compareLines(t, lines[1:], want)
}

// CPROP-59: the share guard counts the sets under github.com/acme/ only: 8 clears of 40 sets pass
// (T-421); with one of the 40 under another organization (8 of 39) they are refused
func TestSyncGuardBaseIsTheGithubOrg(t *testing.T) {
	for _, c := range []struct{ other, exit int }{{0, 0}, {1, 2}, {10, 2}} {
		gh, rf := numberedWorld(t, 9, func(i int) []ghProp {
			if i < 8 {
				return []ghProp{}
			}
			return []ghProp{{"team", "t"}}
		})
		rf.orgSets = 40
		for i := 0; i < 8; i++ {
			rf.repos[numberedUri(i)] = stored{outcome: kChanged, uri: numberedUri(i), cleared: true}
		}
		for i := 0; i < c.other; i++ {
			rf.listing = append(rf.listing, fmt.Sprintf("github.com/beta/o%02d", i))
		}
		out := runSync(t, syncTestOpts(gh), gh, rf)
		if out.exit != c.exit || out.doc(t).GithubOrgSets != 40-c.other {
			t.Errorf("%d other: %s", c.other, out)
		}
	}
}
