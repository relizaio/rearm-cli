package cmd

// The fakes of the syncgithubproperties tests (task CPROP-17, design CPROP-4 round 5 section 4): a
// fake GitHub on httptest.NewTLSServer reached through the production-built client with only
// githubRootCAs set, a fake ReARM batch sender in process, a fixed clock and a recording sleeper.

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
)

const testGithubToken = "ghp_SECRETtoken0123456789"

var syncTestNow = time.Date(2026, 12, 24, 12, 0, 0, 123456000, time.UTC)

const syncTestObservedAt = "2026-12-24T12:00:00.123Z"

// ---------------------------------------------------------------------------------------------
// GitHub fixtures

// ghProp is one property of a fixture repository; value is a string, nil or []string.
type ghProp struct {
	name  string
	value any
}

func ghRepoJSON(id int64, fullName string, props ...ghProp) map[string]any {
	ps := []any{}
	for _, p := range props {
		ps = append(ps, map[string]any{"property_name": p.name, "value": p.value})
	}
	return map[string]any{"repository_id": id, "repository_name": fullName[strings.Index(fullName, "/")+1:],
		"repository_full_name": fullName, "properties": ps}
}

func ghPageBody(t *testing.T, repos ...map[string]any) string {
	t.Helper()
	if repos == nil {
		repos = []map[string]any{}
	}
	b, err := json.Marshal(repos)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fixture reads a recorded body under testdata/syncgithubproperties.
func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "syncgithubproperties", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ghAnswer is one page's answer; link "" means the fake adds rel="next" to the next page when there
// is one, "-" means no Link header.
type ghAnswer struct {
	status  int
	headers map[string]string
	body    string
	link    string
	close   bool // close the connection without an answer
}

type ghRequest struct {
	URI     string
	Headers http.Header
}

// fakeGitHub answers /orgs/<org>/properties/values?per_page=100&page=n with pages[n-1].
type fakeGitHub struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	pages    []ghAnswer
	requests []ghRequest
	extra    func(w http.ResponseWriter, r *http.Request) bool // answers other paths when it returns true
}

func newFakeGitHub(t *testing.T, pages ...ghAnswer) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{t: t, pages: pages}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, ghRequest{URI: r.URL.RequestURI(), Headers: r.Header.Clone()})
	f.mu.Unlock()
	if f.extra != nil && f.extra(w, r) {
		return
	}
	n := 1
	if p := r.URL.Query().Get("page"); p != "" {
		n, _ = strconv.Atoi(p)
	}
	if n < 1 || n > len(f.pages) {
		http.Error(w, "no such page", 404)
		return
	}
	a := f.pages[n-1]
	if a.close {
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close()
		return
	}
	switch {
	case a.link == "" && n < len(f.pages):
		w.Header().Set("Link", fmt.Sprintf(`<%s%s&page=%d>; rel="next", <%s%s&page=%d>; rel="last"`,
			f.srv.URL, r.URL.Path+"?per_page=100", n+1, f.srv.URL, r.URL.Path+"?per_page=100", len(f.pages)))
	case a.link != "" && a.link != "-":
		w.Header().Set("Link", a.link)
	}
	for k, v := range a.headers {
		w.Header().Set(k, v)
	}
	status := a.status
	if status == 0 {
		status = 200
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(a.body))
}

func (f *fakeGitHub) recorded() []ghRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ghRequest(nil), f.requests...)
}

func (f *fakeGitHub) uris() []string {
	var out []string
	for _, r := range f.recorded() {
		out = append(out, r.URI)
	}
	return out
}

// trustFakeGitHub sets the githubRootCAs seam to the fake's certificate for the test.
func trustFakeGitHub(t *testing.T, srvs ...*httptest.Server) {
	t.Helper()
	old := githubRootCAs
	var certs []*x509.Certificate
	for _, s := range srvs {
		certs = append(certs, s.Certificate())
	}
	githubRootCAs = certs
	t.Cleanup(func() { githubRootCAs = old })
}

// ---------------------------------------------------------------------------------------------
// The fake ReARM batch sender

// recordedBatch is one call's input as it goes on the wire.
type recordedBatch struct {
	Entries []struct {
		VcsUri     string `json:"vcsUri"`
		Properties []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"properties"`
	} `json:"entries"`
	ObservedAt     *string `json:"observedAt"`
	DryRun         *bool   `json:"dryRun"`
	AllowMassClear *bool   `json:"allowMassClear"`
	Complete       *bool   `json:"complete"`
	UnlistedAfter  *string `json:"unlistedAfter"`
}

// stored is one repository the fake ReARM holds by the vcsUri the CLI sends.
type stored struct {
	outcome rearm.RepositoryPropertiesOutcomeKind
	reason  string
	uri     string // repositoryUri answered; "" for null
	cleared bool   // a dry run of an empty entry counts as a clear
}

type fakeReARM struct {
	mu       sync.Mutex
	repos    map[string]stored // by sent vcsUri; absent: SKIPPED_NOT_REGISTERED, uri null
	orgSets  int
	listing  []string // stored uris with a set, in byte order
	raw      []string // the wire JSON of every call
	calls    []recordedBatch
	override func(n int, in recordedBatch) (*batchResult, error, bool)
}

func newFakeReARM() *fakeReARM {
	return &fakeReARM{repos: map[string]stored{}, orgSets: 50}
}

func (f *fakeReARM) send(_ context.Context, in *rearm.SetRepositoryPropertiesBatchInput) (*batchResult, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var rec recordedBatch
	_ = json.Unmarshal(b, &rec)
	f.mu.Lock()
	n := len(f.calls)
	f.raw = append(f.raw, string(b))
	f.calls = append(f.calls, rec)
	f.mu.Unlock()
	if f.override != nil {
		if res, err, ok := f.override(n, rec); ok {
			return res, err
		}
	}
	return f.answer(rec), nil
}

// answer is what the fake server answers for a call, without the override.
func (f *fakeReARM) answer(in recordedBatch) *batchResult {
	res := &batchResult{DryRun: *in.DryRun, OrganizationSets: f.orgSets, Outcomes: []*batchOutcome{}, UnlistedVcsUris: []string{}}
	for _, e := range in.Entries {
		s, ok := f.repos[e.VcsUri]
		oc := &batchOutcome{VcsUri: e.VcsUri, Outcome: rearm.RepositoryPropertiesOutcomeKindSkippedNotRegistered}
		if ok {
			oc.Outcome = s.outcome
			if s.reason != "" {
				reason := s.reason
				oc.Reason = &reason
			}
			if s.uri != "" {
				uri := s.uri
				oc.RepositoryUri = &uri
			}
			if s.cleared && len(e.Properties) == 0 && s.outcome == rearm.RepositoryPropertiesOutcomeKindChanged {
				res.ClearedSets++
			}
		}
		res.Outcomes = append(res.Outcomes, oc)
	}
	if in.Complete != nil && *in.Complete {
		var after []string
		for _, u := range f.listing {
			if in.UnlistedAfter == nil || u > *in.UnlistedAfter {
				after = append(after, u)
			}
		}
		if len(after) > 1000 {
			res.UnlistedVcsUris, res.UnlistedMore = after[:1000], true
		} else if after != nil {
			res.UnlistedVcsUris = after
		}
	}
	return res
}

func (f *fakeReARM) recorded() []recordedBatch {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedBatch(nil), f.calls...)
}

// ---------------------------------------------------------------------------------------------
// Running

type syncOutcome struct {
	exit       int
	stdout     string
	stderr     string
	sleeps     []time.Duration
	clockReads int
	readBefore bool // every clock read came before the first GitHub request
	gh         *fakeGitHub
	rf         *fakeReARM
}

func (s syncOutcome) lines() []string {
	t := strings.TrimSuffix(s.stderr, "\n")
	if t == "" {
		return nil
	}
	return strings.Split(t, "\n")
}

func (s syncOutcome) String() string {
	return fmt.Sprintf("exit %d\nstdout:\n%s\nstderr:\n%s", s.exit, s.stdout, s.stderr)
}

// doc decodes stdout as the run's JSON, strictly.
func (s syncOutcome) doc(t *testing.T) syncJSON {
	t.Helper()
	var d syncJSON
	dec := json.NewDecoder(strings.NewReader(s.stdout))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		t.Fatalf("stdout is not the JSON document: %v\n%s", err, s)
	}
	return d
}

// syncTestOpts are the options of a run against gh, with the token set and key auth.
func syncTestOpts(gh *fakeGitHub, args ...string) syncOpts {
	o := syncOpts{GithubOrg: "acme", GithubURL: githubDefaultURL, Token: testGithubToken,
		AuthMode: func() string { return authKey }}
	if gh != nil {
		o.GithubAPIURL, o.GithubAPIURLSet = gh.srv.URL, true
	}
	o.Args = args
	return o
}

func runSync(t *testing.T, o syncOpts, gh *fakeGitHub, rf *fakeReARM) syncOutcome {
	t.Helper()
	if gh != nil {
		trustFakeGitHub(t, gh.srv)
	}
	var stdout, stderr bytes.Buffer
	out := syncOutcome{gh: gh, rf: rf, readBefore: true}
	d := syncDeps{
		Send: rf.send,
		Now: func() time.Time {
			out.clockReads++
			if gh != nil && len(gh.recorded()) > 0 {
				out.readBefore = false
			}
			return syncTestNow
		},
		Sleep:  func(d time.Duration) { out.sleeps = append(out.sleeps, d) },
		Stdout: &stdout,
		Stderr: &stderr,
	}
	out.exit = runSyncGithubProperties(context.Background(), o, d)
	out.stdout, out.stderr = stdout.String(), stderr.String()
	assertNoToken(t, out)
	return out
}

// assertNoToken: the token is in no output and in no recorded request but a GitHub Authorization header.
func assertNoToken(t *testing.T, out syncOutcome) {
	t.Helper()
	if strings.Contains(out.stdout, testGithubToken) || strings.Contains(out.stderr, testGithubToken) {
		t.Errorf("the GitHub token is printed:\n%s", out)
	}
	if out.rf != nil {
		for _, r := range out.rf.raw {
			if strings.Contains(r, testGithubToken) {
				t.Errorf("the GitHub token went to ReARM: %s", r)
			}
		}
	}
	if out.gh != nil {
		for _, r := range out.gh.recorded() {
			if strings.Contains(r.URI, testGithubToken) {
				t.Errorf("the token is in a GitHub URL: %s", r.URI)
			}
			for k, vs := range r.Headers {
				if k == "Authorization" {
					continue
				}
				for _, v := range vs {
					if strings.Contains(v, testGithubToken) {
						t.Errorf("the token is in header %s", k)
					}
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------------------------
// Expectations

func p(prefix string) string { return syncPrefix + prefix }

type kv struct{ k, v string }

func wantBatch(dryRun, complete, allowMassClear bool, unlistedAfter *string, entries ...wantEntry) recordedBatch {
	var b recordedBatch
	obs := syncTestObservedAt
	b.ObservedAt, b.DryRun, b.Complete, b.AllowMassClear, b.UnlistedAfter = &obs, &dryRun, &complete, &allowMassClear, unlistedAfter
	b.Entries = make([]struct {
		VcsUri     string `json:"vcsUri"`
		Properties []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"properties"`
	}, len(entries))
	for i, e := range entries {
		b.Entries[i].VcsUri = e.uri
		b.Entries[i].Properties = make([]struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}, len(e.props))
		for j, pp := range e.props {
			b.Entries[i].Properties[j].Key, b.Entries[i].Properties[j].Value = pp.k, pp.v
		}
	}
	return b
}

type wantEntry struct {
	uri   string
	props []kv
}

func compareBatches(t *testing.T, got, want []recordedBatch) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.MarshalIndent(got, "", " ")
		w, _ := json.MarshalIndent(want, "", " ")
		t.Fatalf("recorded calls differ\ngot  %s\nwant %s", g, w)
	}
}

func compareLines(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stderr lines differ\ngot  %q\nwant %q", got, want)
	}
}

func compareDoc(t *testing.T, got, want syncJSON) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.MarshalIndent(got, "", " ")
		w, _ := json.MarshalIndent(want, "", " ")
		t.Fatalf("JSON differs\ngot  %s\nwant %s", g, w)
	}
}

func sortedCopy(s []string) []string {
	c := append([]string(nil), s...)
	sort.Strings(c)
	return c
}
