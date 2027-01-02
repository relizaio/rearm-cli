package cmd

// Child-process tests of setproperties (task CPROP-21, design CPROP-10 round 4 section 4.4): the real
// Execute in a child of the test binary, the rig of syncGithubPropertiesChild_test.go, with a fake ReARM
// GraphQL server as REARM_URI that answers setPropertiesProgrammatic from a script. T-1029 to T-1034;
// T-1031 runs initConfig in process.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const setPropsChildEnv = "SET_PROPERTIES_TEST_CHILD"

const setPropsTestKeySecret = "REARMsecretKEY0123456789"

type setPropsChildSpec struct {
	Args []string `json:"args"`
}

// TestSetPropertiesChild is the child process; it does nothing otherwise.
func TestSetPropertiesChild(t *testing.T) {
	raw := os.Getenv(setPropsChildEnv)
	if raw == "" {
		t.Skip("runs only as the child of a setproperties test")
	}
	var spec setPropsChildSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		os.Exit(90)
	}
	setPropsNow = func() time.Time { return setPropsTestNow }
	setPropsSleep = func(time.Duration) {}
	rootCmd.SetArgs(spec.Args)
	Execute()
	os.Exit(0)
}

// fakeSetPropsServer answers setPropertiesProgrammatic: replies[i] for call i, past the end CHANGED,
// CI_KEY; a reply is a GraphQL error message or "" for the result. The token endpoint answers 404, so
// the key goes as Basic.
type fakeSetPropsServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	requests int
	inputs   []rearm.SetPropertiesInput
	replies  []string
}

func newFakeSetPropsServer(t *testing.T, replies ...string) *fakeSetPropsServer {
	f := &fakeSetPropsServer{replies: replies}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests++
		if r.URL.Path == rearm.TokenPath {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Query     string `json:"query"`
			Variables struct {
				Write json.RawMessage `json:"write"`
			} `json:"variables"`
		}
		_ = json.Unmarshal(b, &req)
		var in rearm.SetPropertiesInput
		if !strings.Contains(req.Query, "setPropertiesProgrammatic") || json.Unmarshal(req.Variables.Write, &in) != nil {
			http.Error(w, "not a setPropertiesProgrammatic call", 400)
			return
		}
		f.inputs = append(f.inputs, in)
		w.Header().Set("Content-Type", "application/json")
		n := len(f.inputs) - 1
		if n < len(f.replies) && f.replies[n] != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"message": f.replies[n]}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"setPropertiesProgrammatic": map[string]string{
			"outcome": "CHANGED", "source": "CI_KEY", "repositoryUri": "github.com/acme/api"}}})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSetPropsServer) recorded() (int, []rearm.SetPropertiesInput) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests, append([]rearm.SetPropertiesInput{}, f.inputs...)
}

type setPropsChildOpts struct {
	env   []string // added
	unset []string // names dropped from the default child environment
}

// runSetPropsChild runs `rearm <args>` in a child against the fake server; the key secret never
// shows in its output.
func runSetPropsChild(t *testing.T, rs *fakeSetPropsServer, args []string, o setPropsChildOpts) childResult {
	t.Helper()
	specJSON, _ := json.Marshal(setPropsChildSpec{Args: args})
	dropped := func(kv string) bool {
		for _, p := range []string{"REARM_", "rearm_", "HOME=", "ACTIONS_ID_TOKEN_", "LC_ALL=", "TZ=", "GITHUB_", setPropsChildEnv + "="} {
			if strings.HasPrefix(kv, p) {
				return true
			}
		}
		name := strings.ToUpper(kv[:strings.Index(kv, "=")+1])
		return strings.HasSuffix(name, "_PROXY=")
	}
	var env []string
	for _, kv := range os.Environ() {
		if !dropped(kv) {
			env = append(env, kv)
		}
	}
	base := []string{"HOME=" + t.TempDir(), "LC_ALL=C", "TZ=UTC", "REARM_APIKEYID=FREEFORM__o__ord__1", "REARM_APIKEY=" + setPropsTestKeySecret}
	if rs != nil {
		base = append(base, "REARM_URI="+rs.srv.URL)
	}
	for _, kv := range base {
		keep := true
		for _, u := range o.unset {
			if strings.HasPrefix(kv, u+"=") {
				keep = false
			}
		}
		if keep {
			env = append(env, kv)
		}
	}
	env = append(env, o.env...)
	env = append(env, setPropsChildEnv+"="+string(specJSON))
	child := exec.Command(os.Args[0], "-test.run=^TestSetPropertiesChild$")
	child.Env = env
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	err := child.Run()
	res := childResult{stdout: stdout.String(), stderr: stderr.String()}
	if ee, ok := err.(*exec.ExitError); ok {
		res.exit = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("child did not run: %v", err)
	}
	if res.exit >= 90 {
		t.Fatalf("the test child failed to start: %s", res)
	}
	for _, s := range []string{res.stdout, res.stderr} {
		if strings.Contains(s, setPropsTestKeySecret) {
			t.Fatalf("the key secret is printed:\n%s", res)
		}
	}
	return res
}

// T-1029
func TestSetPropsChildKeyOnCommandLine(t *testing.T) {
	keyLine := sp("give the API key secret in the environment variable REARM_APIKEY (or REARM_API_KEY), not with --apikey: a command line shows in process lists and CI logs; nothing was sent") + "\n"
	for _, args := range [][]string{
		{"-k", setPropsTestKeySecret, "setproperties", "--vcsuri", "u", "--property", "a=1"},
		{"setproperties", "--apikey", setPropsTestKeySecret, "--vcsuri", "u", "--property", "a=1"},
		// T-5006 (CPROP-50): two more spellings, read by the shared hook
		{"setproperties", "--apikey=" + setPropsTestKeySecret, "--vcsuri", "u", "--property", "a=1"},
		{"setproperties", "--vcsuri", "u", "--property", "a=1", "-k" + setPropsTestKeySecret},
	} {
		rs := newFakeSetPropsServer(t)
		res := runSetPropsChild(t, rs, args, setPropsChildOpts{unset: []string{"REARM_APIKEY"}})
		if n, _ := rs.recorded(); res.exit != 2 || res.stdout != "" || res.stderr != keyLine || n != 0 {
			t.Errorf("%q: %s\n%d requests", args[:2], res, n)
		}
	}
	rs := newFakeSetPropsServer(t)
	res := runSetPropsChild(t, rs, []string{"setproperties", "--vcsuri", "u", "--property", "a=1"}, setPropsChildOpts{})
	if _, in := rs.recorded(); res.exit != 0 || len(in) != 1 {
		t.Errorf("key in REARM_APIKEY: %s", res)
	}
	// T-5006: a key from a config file is not the command line
	cfg := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(cfg, []byte("apikey: "+setPropsTestKeySecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rs = newFakeSetPropsServer(t)
	res = runSetPropsChild(t, rs, []string{"setproperties", "--vcsuri", "u", "--property", "a=1", "--config", cfg},
		setPropsChildOpts{unset: []string{"REARM_APIKEY"}})
	if _, in := rs.recorded(); res.exit != 0 || len(in) != 1 {
		t.Errorf("key in a config file: %s", res)
	}
}

// T-1030: each flag set through the environment, then through a config file, never on the command line.
func TestSetPropsChildFlagsAreCommandLineOnly(t *testing.T) {
	const uuid = "0b8f5c2e-1d2a-4c3b-9e4f-5a6b7c8d9e0f"
	restBasic, err := filepath.Abs(tdata("rest-basic.json"))
	if err != nil {
		t.Fatal(err)
	}
	restEmpty, _ := filepath.Abs(tdata("rest-empty.json"))
	type cell struct {
		name   string
		env    string // NAME=value; set as REARM_NAME and rearm_NAME
		config string
		args   []string
		check  func(t *testing.T, how string, res childResult, n int, in []rearm.SetPropertiesInput)
	}
	refusedWith := func(line string) func(t *testing.T, how string, res childResult, n int, in []rearm.SetPropertiesInput) {
		return func(t *testing.T, how string, res childResult, n int, in []rearm.SetPropertiesInput) {
			if res.exit != 2 || res.stdout != "" || res.stderr != sp(line)+"\n" || n != 0 {
				t.Errorf("%s: %s\n%d requests", how, res, n)
			}
		}
	}
	oneInput := func(want func(in rearm.SetPropertiesInput) bool) func(t *testing.T, how string, res childResult, n int, in []rearm.SetPropertiesInput) {
		return func(t *testing.T, how string, res childResult, n int, in []rearm.SetPropertiesInput) {
			if res.exit != 0 || len(in) != 1 || !want(in[0]) {
				b, _ := json.Marshal(in)
				t.Errorf("%s: %s\nrecorded %s", how, res, b)
			}
		}
	}
	cells := []cell{
		{"component", "COMPONENT=" + uuid, "component: " + uuid + "\n", []string{"--vcsuri", "u", "--property", "a=1"},
			oneInput(func(in rearm.SetPropertiesInput) bool {
				return in.Component == nil && in.VcsUri != nil && *in.VcsUri == "u"
			})},
		{"vcsuri", "VCSURI=u", "vcsuri: u\n", []string{"--property", "a=1"}, refusedWith("give --vcsuri or --component")},
		{"allow-empty", "ALLOW_EMPTY=true", "allow-empty: true\n", []string{"--vcsuri", "u", "--propertiesfile", restEmpty, "--propertiesformat", "github-rest"},
			refusedWith("no property to send (after --include-key and null values); nothing was sent; pass --allow-empty to clear the set")},
		{"property", "PROPERTY=team=core", "property: [team=core]\n", []string{"--vcsuri", "u", "--allow-empty"},
			oneInput(func(in rearm.SetPropertiesInput) bool { return in.Properties != nil && len(in.Properties) == 0 })},
		{"propertiesfile", "PROPERTIESFILE=" + restBasic, "propertiesfile: " + restBasic + "\n", []string{"--vcsuri", "u", "--propertiesformat", "github-rest"},
			refusedWith("--propertiesformat needs --propertiesfile")},
		{"propertiesformat", "PROPERTIESFORMAT=github-rest", "propertiesformat: github-rest\n", []string{"--vcsuri", "u", "--propertiesfile", restBasic},
			refusedWith("--propertiesfile needs --propertiesformat github-rest or github-event")},
		{"observedat", "OBSERVEDAT=2020-01-01T00:00:00Z", "observedat: 2020-01-01T00:00:00Z\n", []string{"--vcsuri", "u", "--property", "a=1"},
			oneInput(func(in rearm.SetPropertiesInput) bool {
				return in.ObservedAt != nil && *in.ObservedAt == setPropsTestObservedAt
			})},
		{"include-key", "INCLUDE_KEY=team", "include-key: [team]\n", []string{"--vcsuri", "u", "--property", "team=core", "--property", "tier=1"},
			oneInput(func(in rearm.SetPropertiesInput) bool {
				return reflect.DeepEqual(pvs(in.Properties), []pv{{"team", "core"}, {"tier", "1"}})
			})},
	}
	for _, c := range cells {
		for _, how := range []string{"environment", "config file"} {
			rs := newFakeSetPropsServer(t)
			args := append([]string{"setproperties"}, c.args...)
			o := setPropsChildOpts{}
			if how == "environment" {
				// bindFlags reads the rearm_ spelling of a dashed flag; the REARM_ one is set too
				o.env = []string{"REARM_" + c.env, envPrefix + "_" + c.env}
			} else {
				cfg := filepath.Join(t.TempDir(), "rearm.yaml")
				if err := os.WriteFile(cfg, []byte(c.config), 0o600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--config", cfg)
			}
			res := runSetPropsChild(t, rs, args, o)
			n, in := rs.recorded()
			c.check(t, c.name+" through the "+how, res, n, in)
		}
	}
}

// T-1031: the flags of other commands that share a name keep their environment and config bindings.
func TestSetPropsExclusionIsByAnnotation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	oldCfg := cfgFile
	t.Cleanup(func() { cfgFile = oldCfg })
	cfg := filepath.Join(t.TempDir(), "rearm.yaml")
	if err := os.WriteFile(cfg, []byte("component: c1\nvcsuri: v1\nproperty: p1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reset := func(c *cobra.Command) {
		c.LocalFlags() // merges the command's persistent flags into Flags()
		c.Flags().VisitAll(func(f *pflag.Flag) {
			switch f.Name {
			case "component", "vcsuri", "property":
				if sv, ok := f.Value.(pflag.SliceValue); ok {
					_ = sv.Replace(nil)
				} else {
					_ = f.Value.Set("")
				}
				f.Changed = false
			}
		})
	}
	for _, how := range []string{"environment", "config file"} {
		if how == "environment" {
			cfgFile = ""
			t.Setenv("REARM_COMPONENT", "c1")
			t.Setenv("REARM_VCSURI", "v1")
			t.Setenv("REARM_PROPERTY", "p1")
		} else {
			cfgFile = cfg
			for _, k := range []string{"REARM_COMPONENT", "REARM_VCSURI", "REARM_PROPERTY"} {
				os.Unsetenv(k)
			}
		}
		for _, c := range []*cobra.Command{addreleaseCmd, synchronizeBranchesCmd} {
			reset(c)
			initConfig(c)
			if component != "c1" || vcsUri != "v1" {
				t.Errorf("%s through the %s: component %q vcsuri %q", c.Use, how, component, vcsUri)
			}
			reset(c)
		}
		reset(instPropsSecretsCmd)
		initConfig(instPropsSecretsCmd)
		if !reflect.DeepEqual(properties, []string{"p1"}) {
			t.Errorf("instprops through the %s: property %q", how, properties)
		}
		reset(instPropsSecretsCmd)
		reset(setPropertiesCmd)
		initConfig(setPropertiesCmd)
		if setPropsComponent != "" || setPropsVcsUri != "" || len(setPropsProperties) != 0 {
			t.Errorf("setproperties through the %s: %q %q %q", how, setPropsComponent, setPropsVcsUri, setPropsProperties)
		}
		reset(setPropertiesCmd)
	}
}

// T-1032
func TestSetPropsChildDebugPrintsNoSecret(t *testing.T) {
	rs := newFakeSetPropsServer(t)
	res := runSetPropsChild(t, rs, []string{"setproperties", "--vcsuri", acme, "--property", "team=core", "--debug", "true"}, setPropsChildOpts{})
	if res.exit != 0 {
		t.Errorf("default run: %s", res)
	}
	rs = newFakeSetPropsServer(t, "Not authorized")
	res = runSetPropsChild(t, rs, []string{"setproperties", "--vcsuri", acme, "--property", "team=core", "--debug", "true"}, setPropsChildOpts{})
	if res.exit != 1 || !strings.Contains(res.stderr, sp(setPropsNotAuthorized)+"\n") {
		t.Errorf("Not authorized: %s", res)
	}
}

// T-1033
func TestSetPropsChildOutputAndHelp(t *testing.T) {
	rs := newFakeSetPropsServer(t)
	args := []string{"--vcsuri", acme, "--property", "team=core", "--property", "note=a,b"}
	res := runSetPropsChild(t, rs, append([]string{"setproperties"}, args...), setPropsChildOpts{})
	in := runSP(t, args...)
	if res.exit != 0 || res.stdout != in.stdout || !strings.HasSuffix(res.stdout, "}\n") || strings.HasSuffix(res.stdout, "\n\n") {
		t.Fatalf("child differs from the in-process run\nchild %s\nin    %q", res, in.stdout)
	}
	dec := json.NewDecoder(strings.NewReader(res.stdout))
	var doc setPropsJSON
	if err := dec.Decode(&doc); err != nil || dec.More() {
		t.Fatalf("not one JSON document: %v", err)
	}

	help := runSetPropsChild(t, nil, []string{"setproperties", "--help"}, setPropsChildOpts{})
	const long = `Replaces the CI property set of one VCS repository in ReARM, from that
repository's own pipeline. Name the repository with --vcsuri, or with
--component and a component UUID, whose repository is written. Every
component of the repository gets the properties.

Give the properties with --property key=value (repeatable; a value may hold
commas and '='), or with --propertiesfile and --propertiesformat:
  github-rest   the answer of GET /repos/{owner}/{repo}/properties/values
  github-event  the object github.event.repository.custom_properties
A null value or an empty array gives no property; an array gives one
property per element. A file that holds null, an error answer or anything
else is refused, and nothing is sent. --include-key (a glob, repeatable)
keeps only the properties whose name matches.

Prefer github-rest. A github-event file is the snapshot of the event that
started the run and GitHub replays it unchanged when a run is re-run, so an
old set would be written as new: use github-event only on a run's first
attempt. On a re-run (GITHUB_RUN_ATTEMPT above 1) github-event without
--observedat is refused; use github-rest there.

An empty set is refused unless --allow-empty is given, which clears the set;
--allow-empty with no property at all clears it too. --observedat (RFC 3339)
is when the properties were observed at their source; the default is now.

ReARM decides the source and never takes it from the command: CI_FEDERATED
only for a GitHub Actions identity (--auth github-oidc) that writes its own
repository from the base branch of every component, outside a pull_request
event; CI_KEY for every other write. The credential needs write on every
component of the repository. Give the API key secret in REARM_APIKEY, never
with --apikey.

The flags of this command are read from the command line only, never from
the environment or a config file.

Exit codes: 0 when the set was written (changed or unchanged); 1 when ReARM
refused the write or could not be reached; 2 when the command was refused
before anything was sent.`
	if help.exit != 0 || !strings.HasPrefix(help.stdout, long+"\n\nUsage:") {
		t.Fatalf("help:\n%s", help)
	}
}

// T-1034
func TestSetPropsChildFlagErrors(t *testing.T) {
	rs := newFakeSetPropsServer(t)
	res := runSetPropsChild(t, rs, []string{"setproperties", "--vcsuri", acme, "--nope"}, setPropsChildOpts{})
	if res.exit != 2 || res.stdout != "" || !strings.HasPrefix(res.stderr, "Error: unknown flag: --nope\nUsage:\n") {
		t.Errorf("unknown flag: %s", res)
	}
	res = runSetPropsChild(t, rs, []string{"setproperties", "--vcsuri", acme, "--property", "a=1", "extra"}, setPropsChildOpts{})
	if res.exit != 2 || res.stdout != "" || res.stderr != sp("takes no arguments")+"\n" {
		t.Errorf("positional: %s", res)
	}
	if n, _ := rs.recorded(); n != 0 {
		t.Errorf("%d requests", n)
	}
}
