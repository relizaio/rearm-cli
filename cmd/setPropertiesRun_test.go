package cmd

// The run of setproperties in process (task CPROP-21, design CPROP-10 round 4 section 4.3): a fake
// Send, a fixed clock, a recording sleeper and a fake Getenv; T-1012 to T-1028, T-1035 to T-1037.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/pflag"
)

var setPropsTestNow = time.Date(2026, 12, 26, 12, 0, 0, 123456000, time.UTC)

const setPropsTestObservedAt = "2026-12-26T12:00:00.123Z"

func sp(s string) string { return setPropsPrefix + s }

// spReply is one answer of the fake Send.
type spReply struct {
	res *setPropsAnswer
	err error
}

func answer(outcome rearm.RepositoryPropertiesOutcomeKind, source rearm.PropertySource) spReply {
	return spReply{res: &setPropsAnswer{Outcome: outcome, Source: source, RepositoryUri: "github.com/acme/api"}}
}

func gqlRefusal(msg string) spReply { return spReply{err: rearm.GraphQLErrors{{Message: msg}}} }

func tooMany(retryAfter time.Duration) spReply {
	return spReply{err: &rearm.StatusError{StatusCode: 429, RetryAfter: retryAfter}}
}

// spWorld is one in-process run: its arguments, the fake's answers and what it recorded.
type spWorld struct {
	args     []string
	replies  []spReply // per call; past the end CHANGED, CI_KEY
	env      map[string]string
	authMode string
	apiKeyCL bool

	recorded []rearm.SetPropertiesInput
	sleeps   []time.Duration
	nowReads int
	stdout   string
	stderr   string
	exit     int
}

// spOpts parses args with the command's own flag set, as the command line would.
func spOpts(t *testing.T, args []string) setPropsOpts {
	t.Helper()
	f := setPropertiesCmd.Flags()
	f.VisitAll(func(fl *pflag.Flag) {
		if sv, ok := fl.Value.(pflag.SliceValue); ok {
			_ = sv.Replace(nil)
		} else {
			_ = fl.Value.Set(fl.DefValue)
		}
		fl.Changed = false
	})
	if err := f.Parse(args); err != nil {
		t.Fatalf("parse %q: %v", args, err)
	}
	return setPropsOptsFrom(setPropertiesCmd, f.Args())
}

func (w *spWorld) run(t *testing.T) *spWorld {
	t.Helper()
	o := spOpts(t, w.args)
	o.APIKeyOnCommandLine = w.apiKeyCL
	mode := w.authMode
	if mode == "" {
		mode = authKey
	}
	o.AuthMode = func() string { return mode }
	var out, errb bytes.Buffer
	d := setPropsDeps{
		Send: func(_ context.Context, in *rearm.SetPropertiesInput) (*setPropsAnswer, error) {
			// a deep copy, so a later change of the input cannot pass for an identical resend
			var c rearm.SetPropertiesInput
			b, _ := json.Marshal(in)
			_ = json.Unmarshal(b, &c)
			if in.Properties != nil && c.Properties == nil {
				c.Properties = []*rearm.RepositoryPropertyInput{}
			}
			w.recorded = append(w.recorded, c)
			n := len(w.recorded) - 1
			if n < len(w.replies) {
				return w.replies[n].res, w.replies[n].err
			}
			return answer(rearm.RepositoryPropertiesOutcomeKindChanged, rearm.PropertySourceCiKey).res, nil
		},
		ReadFile: readPropertiesFile,
		Now:      func() time.Time { w.nowReads++; return setPropsTestNow },
		Sleep:    func(d time.Duration) { w.sleeps = append(w.sleeps, d) },
		Getenv:   func(k string) string { return w.env[k] },
		Stdout:   &out,
		Stderr:   &errb,
	}
	w.exit = runSetProperties(context.Background(), o, d)
	w.stdout, w.stderr = out.String(), errb.String()
	return w
}

func (w *spWorld) lines() []string {
	s := strings.TrimSuffix(w.stderr, "\n")
	if s == "" {
		return []string{}
	}
	return strings.Split(s, "\n")
}

func (w *spWorld) String() string {
	return fmt.Sprintf("exit %d, %d calls\nstdout:\n%s\nstderr:\n%s", w.exit, len(w.recorded), w.stdout, w.stderr)
}

func (w *spWorld) doc(t *testing.T) setPropsJSON {
	t.Helper()
	var d setPropsJSON
	dec := json.NewDecoder(strings.NewReader(w.stdout))
	if err := dec.Decode(&d); err != nil || dec.More() {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, w)
	}
	return d
}

func runSP(t *testing.T, args ...string) *spWorld {
	t.Helper()
	return (&spWorld{args: args}).run(t)
}

func tdata(name string) string { return filepath.Join("testdata", "setproperties", name) }

const acme = "https://github.com/acme/api"

func spProps(kvs ...string) []*rearm.RepositoryPropertyInput {
	out := []*rearm.RepositoryPropertyInput{}
	for i := 0; i+1 < len(kvs); i += 2 {
		out = append(out, &rearm.RepositoryPropertyInput{Key: kvs[i], Value: kvs[i+1]})
	}
	return out
}

func wantInput(vcsUri, component *string, p []*rearm.RepositoryPropertyInput, observedAt string, allowEmpty *bool) rearm.SetPropertiesInput {
	return rearm.SetPropertiesInput{VcsUri: vcsUri, Component: component, Properties: p, ObservedAt: &observedAt, AllowEmpty: allowEmpty}
}

func compareInputs(t *testing.T, label string, got []rearm.SetPropertiesInput, want ...rearm.SetPropertiesInput) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(want)
		t.Errorf("%s: recorded inputs\n got %s\nwant %s", label, gb, wb)
	}
}

func btrue() *bool { b := true; return &b }

// T-1012
func TestSetPropsRunDefault(t *testing.T) {
	w := runSP(t, "--vcsuri", acme, "--property", "team=core", "--property", "note=a,b")
	compareInputs(t, "default", w.recorded, wantInput(sptr(acme), nil, spProps("team", "core", "note", "a,b"), setPropsTestObservedAt, nil))
	want := `{
  "vcsUri": "https://github.com/acme/api",
  "component": null,
  "observedAt": "2026-12-26T12:00:00.123Z",
  "includeKeys": [],
  "allowEmpty": false,
  "properties": [
    {
      "key": "team",
      "value": "core"
    },
    {
      "key": "note",
      "value": "a,b"
    }
  ],
  "result": "OK",
  "error": null,
  "outcome": "CHANGED",
  "source": "CI_KEY",
  "repositoryUri": "github.com/acme/api"
}
`
	if w.exit != 0 || w.stdout != want || !reflect.DeepEqual(w.lines(), []string{sp("github.com/acme/api: CHANGED, source CI_KEY, 2 properties")}) || w.nowReads != 1 {
		t.Errorf("%s\nclock read %d times", w, w.nowReads)
	}
}

// T-1013, T-1014
func TestSetPropsRunFileFormats(t *testing.T) {
	rest := runSP(t, "--vcsuri", acme, "--propertiesfile", tdata("rest-basic.json"), "--propertiesformat", "github-rest", "--include-key", "team", "--include-key", "lang")
	compareInputs(t, "github-rest", rest.recorded, wantInput(sptr(acme), nil, spProps("team", "core", "lang", "java", "lang", "ts"), setPropsTestObservedAt, nil))
	if rest.exit != 0 || !reflect.DeepEqual(rest.doc(t).IncludeKeys, []string{"team", "lang"}) {
		t.Errorf("github-rest: %s", rest)
	}
	event := runSP(t, "--vcsuri", acme, "--propertiesfile", tdata("event-basic.json"), "--propertiesformat", "github-event", "--include-key", "team", "--include-key", "lang")
	if event.exit != 0 || !reflect.DeepEqual(event.recorded, rest.recorded) || event.stdout != rest.stdout {
		t.Errorf("github-event differs from github-rest: %s", event)
	}
}

// T-1015
func TestSetPropsRunEmptySet(t *testing.T) {
	emptyLine := sp("no property to send (after --include-key and null values); nothing was sent; pass --allow-empty to clear the set")
	w := runSP(t, "--vcsuri", acme, "--propertiesfile", tdata("rest-empty.json"), "--propertiesformat", "github-rest")
	if w.exit != 2 || len(w.recorded) != 0 || w.stdout != "" || !reflect.DeepEqual(w.lines(), []string{emptyLine}) {
		t.Errorf("rest-empty without --allow-empty: %s", w)
	}
	for _, args := range [][]string{
		{"--vcsuri", acme, "--propertiesfile", tdata("rest-empty.json"), "--propertiesformat", "github-rest", "--allow-empty"},
		{"--vcsuri", acme, "--propertiesfile", tdata("event-empty.json"), "--propertiesformat", "github-event", "--allow-empty"},
		{"--vcsuri", acme, "--allow-empty"},
	} {
		w := runSP(t, args...)
		compareInputs(t, strings.Join(args, " "), w.recorded, wantInput(sptr(acme), nil, spProps(), setPropsTestObservedAt, btrue()))
		d := w.doc(t)
		if w.exit != 0 || !d.AllowEmpty || d.Properties == nil || len(d.Properties) != 0 || !strings.Contains(w.stdout, `"properties": []`) {
			t.Errorf("%q: %s", args, w)
		}
	}
	w = runSP(t, "--vcsuri", acme, "--property", "team=core", "--include-key", "nope")
	if w.exit != 2 || len(w.recorded) != 0 || w.stdout != "" ||
		!reflect.DeepEqual(w.lines(), []string{sp(`--include-key "nope" matches no property of the input`), emptyLine}) {
		t.Errorf("filtered to nothing: %s", w)
	}
}

// T-1016
func TestSetPropsRunNullFile(t *testing.T) {
	for _, format := range []string{"github-rest", "github-event"} {
		for _, allow := range []bool{false, true} {
			args := []string{"--vcsuri", acme, "--propertiesfile", tdata("null.json"), "--propertiesformat", format}
			if allow {
				args = append(args, "--allow-empty")
			}
			w := runSP(t, args...)
			want := sp("--propertiesfile is not a " + format + " document: null (the source was not available); nothing was sent")
			if w.exit != 2 || len(w.recorded) != 0 || w.stdout != "" || !reflect.DeepEqual(w.lines(), []string{want}) {
				t.Errorf("%s allow-empty %v: %s", format, allow, w)
			}
		}
	}
}

// T-1017
func TestSetPropsRunErrorObject(t *testing.T) {
	restLine := sp("--propertiesfile is not a github-rest document: an object, not an array (a GitHub error answer?); nothing was sent")
	eventLine := sp("--propertiesfile is not a github-event document: looks like a GitHub error answer (message and documentation_url); nothing was sent")
	cells := []struct {
		args []string
		want string
	}{
		{[]string{"--propertiesformat", "github-rest"}, restLine},
		{[]string{"--propertiesformat", "github-rest", "--allow-empty"}, restLine},
		{[]string{"--propertiesformat", "github-event"}, eventLine},
	}
	for _, c := range cells {
		w := runSP(t, append([]string{"--vcsuri", acme, "--propertiesfile", tdata("error-object.json")}, c.args...)...)
		if w.exit != 2 || len(w.recorded) != 0 || w.stdout != "" || !reflect.DeepEqual(w.lines(), []string{c.want}) {
			t.Errorf("%q: %s", c.args, w)
		}
	}
}

// spWriteTemp writes bytes to a file under t.TempDir().
func spWriteTemp(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// T-1018
func TestSetPropsRunHostileWords(t *testing.T) {
	w := runSP(t, "--vcsuri", acme, "--property", "source=CI_FEDERATED", "--property", "outcome=CHANGED", "--property", "allowEmpty=true",
		"--property", "vcsUri=github.com/other/x", "--property", "null=null", "--property", "component=none")
	compareInputs(t, "hostile", w.recorded, wantInput(sptr(acme), nil,
		spProps("source", "CI_FEDERATED", "outcome", "CHANGED", "allowEmpty", "true", "vcsUri", "github.com/other/x", "null", "null", "component", "none"),
		setPropsTestObservedAt, nil))
	if d := w.doc(t); w.exit != 0 || d.Source == nil || *d.Source != rearm.PropertySourceCiKey {
		t.Errorf("%s", w)
	}
	f := spWriteTemp(t, "e.json", []byte(`{"a":"null","b":null}`))
	w = runSP(t, "--vcsuri", acme, "--propertiesfile", f, "--propertiesformat", "github-event")
	compareInputs(t, "null string", w.recorded, wantInput(sptr(acme), nil, spProps("a", "null"), setPropsTestObservedAt, nil))
}

func spAssertASCII(t *testing.T, label, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if (s[i] < 0x20 || s[i] > 0x7e) && s[i] != '\n' {
			t.Errorf("%s: byte %#x at %d", label, s[i], i)
			return
		}
	}
}

// T-1019
func TestSetPropsRunControlCharacters(t *testing.T) {
	f := spWriteTemp(t, "e.json", []byte(`{"a":"x\u0000y","b":"\u001b[2J","c":"caf\u00e9"}`))
	charset := "properties[0]: the value may hold only printable ASCII characters (space to tilde)"
	w := (&spWorld{args: []string{"--vcsuri", acme, "--propertiesfile", f, "--propertiesformat", "github-event"},
		replies: []spReply{gqlRefusal(charset)}}).run(t)
	compareInputs(t, "control", w.recorded, wantInput(sptr(acme), nil, spProps("a", "x\x00y", "b", "\x1b[2J", "c", "caf\xc3\xa9"), setPropsTestObservedAt, nil))
	d := w.doc(t)
	wantErr := "ReARM refused the write: " + charset + "; nothing was written"
	if w.exit != 1 || d.Result != setPropsResultFailed || d.Error == nil || *d.Error != wantErr || d.Outcome != nil || d.Source != nil || d.RepositoryUri != nil {
		t.Errorf("%s", w)
	}
	if !reflect.DeepEqual(w.lines(), []string{sp(wantErr)}) {
		t.Errorf("stderr: %q", w.lines())
	}
	spAssertASCII(t, "stdout", w.stdout)
	spAssertASCII(t, "stderr", w.stderr)
	if !reflect.DeepEqual(pvsJSON(d.Properties), []pv{{"a", "x\x00y"}, {"b", "\x1b[2J"}, {"c", "caf\xc3\xa9"}}) {
		t.Errorf("JSON values: %q", d.Properties)
	}
}

func pvsJSON(p []syncPropJSON) []pv {
	out := []pv{}
	for _, e := range p {
		out = append(out, pv{e.Key, e.Value})
	}
	return out
}

// T-1020
func TestSetPropsRunCapHint(t *testing.T) {
	values := make([]string, 0, 201)
	for i := 0; i <= 200; i++ {
		values = append(values, fmt.Sprintf("v%03d", i))
	}
	b, _ := json.Marshal(map[string][]string{"lang": values})
	f := spWriteTemp(t, "e.json", b)
	cells := []struct{ msg, line string }{
		{"properties: more than 200 entries", "ReARM refused the write: properties: more than 200 entries; send fewer keys with --include-key; nothing was written"},
		{"properties: more than 100 different keys", "ReARM refused the write: properties: more than 100 different keys; send fewer keys with --include-key; nothing was written"},
		{"properties[3]: the value is longer than 256 characters", "ReARM refused the write: properties[3]: the value is longer than 256 characters; nothing was written"},
	}
	for _, c := range cells {
		w := (&spWorld{args: []string{"--vcsuri", acme, "--propertiesfile", f, "--propertiesformat", "github-event"}, replies: []spReply{gqlRefusal(c.msg)}}).run(t)
		want := []*rearm.RepositoryPropertyInput{}
		for _, v := range values {
			want = append(want, &rearm.RepositoryPropertyInput{Key: "lang", Value: v})
		}
		compareInputs(t, c.msg, w.recorded, wantInput(sptr(acme), nil, want, setPropsTestObservedAt, nil))
		if w.exit != 1 || !reflect.DeepEqual(w.lines(), []string{sp(c.line)}) {
			t.Errorf("%s: %s", c.msg, w)
		}
	}
}

// T-1021
func TestSetPropsRunServerAnswers(t *testing.T) {
	cells := []struct{ msg, line string }{
		{"Not authorized", setPropsNotAuthorized},
		{"Validation error (FieldUndefined@[setPropertiesProgrammatic]) : Field 'setPropertiesProgrammatic' in type 'Mutation' is undefined", setPropsTooOld},
		{"setPropertiesProgrammatic is not available on the programmatic endpoint", setPropsTooOld},
		{"observedAt: the stored CI_KEY set of this repository was observed later", "ReARM refused the write: observedAt: the stored CI_KEY set of this repository was observed later; nothing was written"},
		{"observedAt: more than 5 minutes ahead of the server time", "ReARM refused the write: observedAt: more than 5 minutes ahead of the server time; nothing was written"},
		{"component: has no VCS repository", "ReARM refused the write: component: has no VCS repository; nothing was written"},
		{"vcsUri or component: give exactly one", "ReARM refused the write: vcsUri or component: give exactly one; nothing was written"},
	}
	for _, c := range cells {
		w := (&spWorld{args: []string{"--vcsuri", acme, "--property", "team=core"}, replies: []spReply{gqlRefusal(c.msg)}}).run(t)
		d := w.doc(t)
		if w.exit != 1 || len(w.recorded) != 1 || !reflect.DeepEqual(w.lines(), []string{sp(c.line)}) ||
			d.Result != setPropsResultFailed || d.Error == nil || *d.Error != c.line {
			t.Errorf("%s: %s", c.msg, w)
		}
	}
	// the exact not-authorized line of 3.5
	if setPropsNotAuthorized != "ReARM answered Not authorized: the credential may not write this repository's properties, or the repository is not registered in its organization (ReARM does not say which); the credential needs write on every component of the repository (an ORGANIZATION_RW key, a COMPONENT key only when its component is the repository's only one, or a FREEFORM, USER or federated identity with write on each), and a repository with no component takes organization-wide write; for a uri that two repositories match, use --component; nothing was written" ||
		setPropsTooOld != "the ReARM server does not support setting repository properties from CI (setPropertiesProgrammatic); upgrade ReARM; nothing was written" {
		t.Error("a 3.5 line changed")
	}
}

// T-1022
func TestSetPropsRunRateLimit(t *testing.T) {
	base := []string{"--vcsuri", acme, "--property", "team=core"}
	in := wantInput(sptr(acme), nil, spProps("team", "core"), setPropsTestObservedAt, nil)
	written := sp("github.com/acme/api: CHANGED, source CI_KEY, 1 properties")

	w := (&spWorld{args: base, replies: []spReply{tooMany(7 * time.Second)}}).run(t)
	compareInputs(t, "7 s", w.recorded, in, in)
	if w.exit != 0 || !reflect.DeepEqual(w.sleeps, []time.Duration{7 * time.Second}) ||
		!reflect.DeepEqual(w.lines(), []string{sp("ReARM rate limit; waiting 7 s (retry 1 of 3)"), written}) {
		t.Errorf("7 s: %s %v", w, w.sleeps)
	}

	w = (&spWorld{args: base, replies: []spReply{tooMany(time.Second), tooMany(time.Second), tooMany(time.Second), tooMany(time.Second)}}).run(t)
	compareInputs(t, "four", w.recorded, in, in, in, in)
	d := w.doc(t)
	if w.exit != 1 || len(w.sleeps) != 3 || d.Result != setPropsResultFailed || d.Error == nil ||
		!strings.HasPrefix(*d.Error, "the call to ReARM failed: ") || !strings.HasSuffix(*d.Error, "; it may or may not have been written; running again is safe") ||
		!reflect.DeepEqual(w.lines(), []string{sp("ReARM rate limit; waiting 1 s (retry 1 of 3)"), sp("ReARM rate limit; waiting 1 s (retry 2 of 3)"),
			sp("ReARM rate limit; waiting 1 s (retry 3 of 3)"), sp(*d.Error)}) {
		t.Errorf("four: %s", w)
	}

	for _, c := range []struct {
		after, wait time.Duration
	}{{0, 30 * time.Second}, {500 * time.Second, 120 * time.Second}} {
		w = (&spWorld{args: base, replies: []spReply{tooMany(c.after)}}).run(t)
		line := sp(fmt.Sprintf("ReARM rate limit; waiting %d s (retry 1 of 3)", int(c.wait/time.Second)))
		if w.exit != 0 || !reflect.DeepEqual(w.sleeps, []time.Duration{c.wait}) || !reflect.DeepEqual(w.lines(), []string{line, written}) {
			t.Errorf("Retry-After %v: %s", c.after, w)
		}
	}
}

// T-1023, T-1024
func TestSetPropsRunCallFailed(t *testing.T) {
	transport := "the call to ReARM failed: dial tcp 127.0.0.1:1: connect: connection refused; it may or may not have been written; running again is safe"
	noResult := "the call to ReARM failed: the answer holds no setPropertiesProgrammatic result; it may or may not have been written; running again is safe"
	for _, c := range []struct {
		reply spReply
		line  string
	}{
		{spReply{err: errors.New("dial tcp 127.0.0.1:1: connect: connection refused")}, transport},
		{spReply{}, noResult},
	} {
		w := (&spWorld{args: []string{"--vcsuri", acme, "--property", "team=core"}, replies: []spReply{c.reply}}).run(t)
		d := w.doc(t)
		if w.exit != 1 || d.Result != setPropsResultFailed || d.Error == nil || *d.Error != c.line || !reflect.DeepEqual(w.lines(), []string{sp(c.line)}) {
			t.Errorf("%s", w)
		}
	}
	// the production decoder answers nil for {"setPropertiesProgrammatic":null}
	var resp rearm.SetPropertiesProgrammaticResponse
	if err := json.Unmarshal([]byte(`{"setPropertiesProgrammatic":null}`), &resp); err != nil || resp.SetPropertiesProgrammatic != nil {
		t.Errorf("decoded %v %v", resp.SetPropertiesProgrammatic, err)
	}
}

// T-1025, T-1026
func TestSetPropsRunSourceNotice(t *testing.T) {
	notice := sp("the write was stored as CI_KEY, not CI_FEDERATED: ReARM stores CI_FEDERATED only for the repository's own identity, admitted by a trust rule granting READ_WRITE or more, writing from the base branch of every component, outside a pull_request event")
	cells := []struct {
		mode    string
		reply   spReply
		want    []string
		outcome rearm.RepositoryPropertiesOutcomeKind
		source  rearm.PropertySource
	}{
		{authGitHubOIDC, answer(rearm.RepositoryPropertiesOutcomeKindChanged, rearm.PropertySourceCiKey),
			[]string{sp("github.com/acme/api: CHANGED, source CI_KEY, 1 properties"), notice}, rearm.RepositoryPropertiesOutcomeKindChanged, rearm.PropertySourceCiKey},
		{authGitHubOIDC, answer(rearm.RepositoryPropertiesOutcomeKindChanged, rearm.PropertySourceCiFederated),
			[]string{sp("github.com/acme/api: CHANGED, source CI_FEDERATED, 1 properties")}, rearm.RepositoryPropertiesOutcomeKindChanged, rearm.PropertySourceCiFederated},
		{authKey, answer(rearm.RepositoryPropertiesOutcomeKindChanged, rearm.PropertySourceCiKey),
			[]string{sp("github.com/acme/api: CHANGED, source CI_KEY, 1 properties")}, rearm.RepositoryPropertiesOutcomeKindChanged, rearm.PropertySourceCiKey},
		{authKey, answer(rearm.RepositoryPropertiesOutcomeKindUnchanged, rearm.PropertySourceCiKey),
			[]string{sp("github.com/acme/api: UNCHANGED, source CI_KEY, 1 properties")}, rearm.RepositoryPropertiesOutcomeKindUnchanged, rearm.PropertySourceCiKey},
	}
	for i, c := range cells {
		w := (&spWorld{args: []string{"--vcsuri", acme, "--property", "team=core"}, authMode: c.mode, replies: []spReply{c.reply}}).run(t)
		d := w.doc(t)
		if w.exit != 0 || !reflect.DeepEqual(w.lines(), c.want) || d.Outcome == nil || *d.Outcome != c.outcome || d.Source == nil || *d.Source != c.source {
			t.Errorf("cell %d: %s", i, w)
		}
	}
}

// T-1027
func TestSetPropsRunObservedAtFlag(t *testing.T) {
	w := runSP(t, "--vcsuri", acme, "--property", "team=core", "--observedat", "2026-12-25T23:59:59.5-01:00")
	compareInputs(t, "observedat", w.recorded, wantInput(sptr(acme), nil, spProps("team", "core"), "2026-12-26T00:59:59.500Z", nil))
	if w.exit != 0 || w.doc(t).ObservedAt != "2026-12-26T00:59:59.500Z" || w.nowReads != 0 {
		t.Errorf("%s, clock read %d times", w, w.nowReads)
	}
}

// T-1036
func TestSetPropsRunBoundedNames(t *testing.T) {
	long := strings.Repeat("a", 1000)
	a75 := strings.Repeat("a", 75)
	f1 := spWriteTemp(t, "n.json", []byte(`{"`+long+`":5}`))
	f2 := spWriteTemp(t, "d.json", []byte(`{"`+long+`":"x","`+long+`":"y"}`))
	cells := []struct {
		args []string
		want []string
	}{
		{[]string{"--propertiesfile", f1, "--propertiesformat", "github-event"},
			[]string{sp(`--propertiesfile is not a github-event document: property "` + a75 + `"...: the value is not a string, null or an array of strings; nothing was sent`)}},
		{[]string{"--propertiesfile", f2, "--propertiesformat", "github-event"},
			[]string{sp(`--propertiesfile is not a github-event document: the property "` + a75 + `"... appears twice; nothing was sent`)}},
		{[]string{"--property", "team=core", "--include-key", "[" + strings.Repeat("b", 199)},
			[]string{sp(`--include-key "[` + strings.Repeat("b", 74) + `"... is not a valid pattern`)}},
		{[]string{"--property", "team=core", "--include-key", strings.Repeat("c", 200)},
			[]string{sp(`--include-key "` + strings.Repeat("c", 75) + `"... matches no property of the input`),
				sp("no property to send (after --include-key and null values); nothing was sent; pass --allow-empty to clear the set")}},
	}
	for i, c := range cells {
		w := runSP(t, append([]string{"--vcsuri", acme}, c.args...)...)
		if w.exit != 2 || len(w.recorded) != 0 || !reflect.DeepEqual(w.lines(), c.want) {
			t.Errorf("cell %d: %s", i, w)
		}
		for _, l := range w.lines() {
			if len(l) > 400 {
				t.Errorf("cell %d: a line of %d bytes", i, len(l))
			}
		}
	}
	// one-field cell: a 75-character name is printed whole
	if got := quoteName(a75); got != `"`+a75+`"` {
		t.Errorf("75 runes: %s", got)
	}
}

// T-1037
func TestSetPropsRunReplayedEvent(t *testing.T) {
	event := []string{"--vcsuri", acme, "--propertiesfile", tdata("event-basic.json"), "--propertiesformat", "github-event"}
	refused := sp("--propertiesformat github-event on a re-run (GITHUB_RUN_ATTEMPT 2) would write the first attempt's event as new; use github-rest, which reads the properties now; nothing was sent")
	run := func(args []string, env map[string]string) *spWorld {
		return (&spWorld{args: args, env: env}).run(t)
	}
	w := run(event, map[string]string{"GITHUB_RUN_ATTEMPT": "2"})
	if w.exit != 2 || len(w.recorded) != 0 || w.stdout != "" || !reflect.DeepEqual(w.lines(), []string{refused}) ||
		!strings.Contains(refused, "github-rest") || strings.Contains(refused, "--observedat") {
		t.Errorf("attempt 2: %s", w)
	}
	w = run(append(append([]string{}, event...), "--observedat", "2026-12-26T11:00:00Z"), map[string]string{"GITHUB_RUN_ATTEMPT": "2"})
	if w.exit != 0 || len(w.recorded) != 1 || *w.recorded[0].ObservedAt != "2026-12-26T11:00:00.000Z" {
		t.Errorf("attempt 2 with --observedat: %s", w)
	}
	for _, env := range []map[string]string{{"GITHUB_RUN_ATTEMPT": "1"}, {}, {"GITHUB_RUN_ATTEMPT": ""}, {"GITHUB_RUN_ATTEMPT": "x"},
		{"GITHUB_RUN_ATTEMPT": "+2"}, {"GITHUB_RUN_ATTEMPT": "99999999999999999999"}} {
		w = run(event, env)
		if w.exit != 0 || len(w.recorded) != 1 || *w.recorded[0].ObservedAt != setPropsTestObservedAt {
			t.Errorf("%v: %s", env, w)
		}
	}
	w = run([]string{"--vcsuri", acme, "--propertiesfile", tdata("rest-basic.json"), "--propertiesformat", "github-rest"}, map[string]string{"GITHUB_RUN_ATTEMPT": "2"})
	if w.exit != 0 || len(w.recorded) != 1 {
		t.Errorf("github-rest on attempt 2: %s", w)
	}
	w = run(event, map[string]string{"GITHUB_RUN_ATTEMPT": "02"})
	if w.exit != 2 || len(w.recorded) != 0 || !reflect.DeepEqual(w.lines(), []string{refused}) {
		t.Errorf("02: %s", w)
	}
}

// T-1035
func TestSetPropsRunComponentTarget(t *testing.T) {
	const upper = "0B8F5C2E-1D2A-4C3B-9E4F-5A6B7C8D9E0F"
	w := runSP(t, "--component", upper, "--property", "team=core")
	want := wantInput(nil, sptr(upper), spProps("team", "core"), setPropsTestObservedAt, nil)
	compareInputs(t, "component", w.recorded, want)
	outcome, source, uri := rearm.RepositoryPropertiesOutcomeKindChanged, rearm.PropertySourceCiKey, "github.com/acme/api"
	wantDoc := setPropsJSON{VcsUri: nil, Component: sptr(upper), ObservedAt: setPropsTestObservedAt, IncludeKeys: []string{}, AllowEmpty: false,
		Properties: []syncPropJSON{{Key: "team", Value: "core"}}, Result: setPropsResultOK, Outcome: &outcome, Source: &source, RepositoryUri: &uri}
	if d := w.doc(t); !reflect.DeepEqual(d, wantDoc) {
		t.Errorf("JSON %+v", d)
	}
	if w.exit != 0 || !reflect.DeepEqual(w.lines(), []string{sp("github.com/acme/api: CHANGED, source CI_KEY, 1 properties")}) {
		t.Errorf("%s", w)
	}
	// one-field cells: each wrong build fails the compare
	lower := strings.ToLower(upper)
	for name, wrong := range map[string]rearm.SetPropertiesInput{
		"component as vcsUri": wantInput(sptr(upper), nil, spProps("team", "core"), setPropsTestObservedAt, nil),
		"both sent":           wantInput(sptr(upper), sptr(upper), spProps("team", "core"), setPropsTestObservedAt, nil),
		"lower-cased":         wantInput(nil, &lower, spProps("team", "core"), setPropsTestObservedAt, nil),
	} {
		if reflect.DeepEqual(wrong, want) {
			t.Errorf("one-field cell %s does not fail", name)
		}
	}
	nullComponent := wantDoc
	nullComponent.Component = nil
	if reflect.DeepEqual(nullComponent, wantDoc) {
		t.Error("one-field cell JSON component null does not fail")
	}
}

// T-1028
func TestSetPropsRunLocalRefusals(t *testing.T) {
	file := tdata("rest-basic.json")
	cells := []struct {
		name     string
		args     []string
		apiKeyCL bool
		want     string
	}{
		{"positional", []string{"--vcsuri", acme, "--property", "a=1", "extra"}, false, "takes no arguments"},
		{"key on the command line", []string{"--vcsuri", acme, "--property", "a=1"}, true, "give the API key secret in the environment variable REARM_APIKEY (or REARM_API_KEY), not with --apikey: a command line shows in process lists and CI logs; nothing was sent"},
		{"no target", []string{"--property", "a=1"}, false, "give --vcsuri or --component"},
		{"both targets", []string{"--vcsuri", acme, "--component", "0b8f5c2e-1d2a-4c3b-9e4f-5a6b7c8d9e0f", "--property", "a=1"}, false, "give --vcsuri or --component, not both"},
		{"empty vcsuri", []string{"--vcsuri", "", "--property", "a=1"}, false, "--vcsuri is empty"},
		{"component name", []string{"--component", "api-service", "--property", "a=1"}, false, "--component must be a component UUID (names are not resolved here)"},
		{"both inputs", []string{"--vcsuri", acme, "--property", "a=1", "--propertiesfile", file, "--propertiesformat", "github-rest"}, false, "--property and --propertiesfile are mutually exclusive"},
		{"format without file", []string{"--vcsuri", acme, "--property", "a=1", "--propertiesformat", "github-rest"}, false, "--propertiesformat needs --propertiesfile"},
		{"file without format", []string{"--vcsuri", acme, "--propertiesfile", file}, false, "--propertiesfile needs --propertiesformat github-rest or github-event"},
		{"bad format", []string{"--vcsuri", acme, "--propertiesfile", file, "--propertiesformat", "GitHub-Rest"}, false, "--propertiesformat must be github-rest or github-event"},
		{"no input", []string{"--vcsuri", acme}, false, "give --property or --propertiesfile, or --allow-empty alone to clear the set"},
		{"property without =", []string{"--vcsuri", acme, "--property", "a=1", "--property", "secretvalue"}, false, "--property #2 must be key=value"},
		{"property empty key", []string{"--vcsuri", acme, "--property", "=secretvalue"}, false, "--property #1 has an empty key"},
		{"bad glob", []string{"--vcsuri", acme, "--property", "a=1", "--include-key", "["}, false, `--include-key "[" is not a valid pattern`},
		{"bad observedat", []string{"--vcsuri", acme, "--property", "a=1", "--observedat", "yesterday"}, false, "--observedat must be an RFC 3339 time such as 2026-12-26T12:00:00Z"},
		{"file missing", []string{"--vcsuri", acme, "--propertiesfile", filepath.Join(t.TempDir(), "none.json"), "--propertiesformat", "github-rest"}, false, "cannot read --propertiesfile: it does not exist; nothing was sent"},
		{"file a directory", []string{"--vcsuri", acme, "--propertiesfile", t.TempDir(), "--propertiesformat", "github-rest"}, false, "--propertiesfile is not a regular file; nothing was sent"},
		{"file not UTF-8", []string{"--vcsuri", acme, "--propertiesfile", spWriteTemp(t, "ff.json", []byte("[\"\xff\"]")), "--propertiesformat", "github-rest"}, false, "--propertiesfile is not UTF-8 text; nothing was sent"},
		{"file too large", []string{"--vcsuri", acme, "--propertiesfile", spWriteTemp(t, "big.json", bytes.Repeat([]byte(" "), propsFileMaxBytes+1)), "--propertiesformat", "github-rest"}, false, "--propertiesfile is larger than 1 MiB; nothing was sent"},
		{"order: positional first", []string{"--vcsuri", acme, "--component", "0b8f5c2e-1d2a-4c3b-9e4f-5a6b7c8d9e0f", "extra"}, false, "takes no arguments"},
		{"order: target before observedat", []string{"--vcsuri", acme, "--component", "0b8f5c2e-1d2a-4c3b-9e4f-5a6b7c8d9e0f", "--property", "a=1", "--observedat", "yesterday"}, false, "give --vcsuri or --component, not both"},
	}
	for _, c := range cells {
		w := (&spWorld{args: c.args, apiKeyCL: c.apiKeyCL}).run(t)
		if w.exit != 2 || w.stdout != "" || len(w.recorded) != 0 || !reflect.DeepEqual(w.lines(), []string{sp(c.want)}) {
			t.Errorf("%s: %s\nwant %q", c.name, w, sp(c.want))
		}
		if strings.Contains(w.stderr, "secretvalue") {
			t.Errorf("%s: the flag text is printed", c.name)
		}
	}
}
