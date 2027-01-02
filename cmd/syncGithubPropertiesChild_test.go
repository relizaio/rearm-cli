package cmd

// Child-process tests of syncgithubproperties (task CPROP-17, design CPROP-4 round 5 section 4.5): the
// real Execute in a child of the test binary, the rig of importCheckHarness_test.go, with the fake
// ReARM GraphQL server as REARM_URI and an API key in REARM_APIKEYID / REARM_APIKEY. The fake GitHub's
// certificate and the allowed hosts reach the child through its spec, which the test binary reads and
// assigns to githubRootCAs and githubDialContext; production code never reads the spec.

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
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
)

const syncChildEnv = "SYNC_GITHUB_PROPERTIES_TEST_CHILD"

const testReARMKeySecret = "rearmSECRETkey0123456789"

type syncChildSpec struct {
	Args  []string          `json:"args"`
	Cert  []byte            `json:"cert"`  // DER of the fake GitHub's certificate
	Allow map[string]string `json:"allow"` // host -> address the test dial reaches
}

// TestSyncGithubPropertiesChild is the child process; it does nothing otherwise.
func TestSyncGithubPropertiesChild(t *testing.T) {
	raw := os.Getenv(syncChildEnv)
	if raw == "" {
		t.Skip("runs only as the child of a syncgithubproperties test")
	}
	var spec syncChildSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		os.Exit(90)
	}
	if len(spec.Cert) > 0 {
		cert, err := x509.ParseCertificate(spec.Cert)
		if err != nil {
			os.Exit(91)
		}
		githubRootCAs = []*x509.Certificate{cert}
	}
	githubDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		target, ok := spec.Allow[host]
		if !ok {
			return nil, fmt.Errorf("test transport: %s not allowed", host)
		}
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}
	syncGithubNow = func() time.Time { return syncTestNow }
	syncGithubSleep = func(time.Duration) {}
	rootCmd.SetArgs(spec.Args)
	Execute()
	os.Exit(0)
}

// fakeReARMServer is a fakeReARM behind the programmatic GraphQL endpoint; the token endpoint
// answers 404, so the key goes as Basic, as to an older server. It records each request's path and
// body, and its Authorization header (CPROP-50).
type fakeReARMServer struct {
	rf     *fakeReARM
	srv    *httptest.Server
	mu     sync.Mutex
	bodies []string
	auths  []string
}

func newFakeReARMServer(t *testing.T, rf *fakeReARM) *fakeReARMServer {
	f := &fakeReARMServer{rf: rf}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies = append(f.bodies, r.URL.Path+" "+string(b))
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if r.URL.Path == rearm.TokenPath {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Variables struct {
				Batch json.RawMessage `json:"batch"`
			} `json:"variables"`
		}
		_ = json.Unmarshal(b, &req)
		var in rearm.SetRepositoryPropertiesBatchInput
		if err := json.Unmarshal(req.Variables.Batch, &in); err != nil || in.DryRun == nil {
			http.Error(w, "not a batch", 400)
			return
		}
		res, err := rf.send(r.Context(), &in)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"message": err.Error()}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"setRepositoryPropertiesBatch": res}})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type syncChildOpts struct {
	env   []string // added
	unset []string // names dropped from the default child environment
}

// runSyncChild runs `rearm <args>` in a child against the fakes.
func runSyncChild(t *testing.T, gh *fakeGitHub, rs *fakeReARMServer, args []string, o syncChildOpts) childResult {
	t.Helper()
	spec := syncChildSpec{Args: args, Allow: map[string]string{}}
	if gh != nil {
		spec.Cert = gh.srv.Certificate().Raw
		addr := gh.srv.Listener.Addr().String()
		host, _, _ := net.SplitHostPort(addr)
		spec.Allow[host] = addr
	}
	specJSON, _ := json.Marshal(spec)
	dropped := func(kv string) bool {
		for _, p := range []string{"REARM_", "rearm_", "HOME=", "ACTIONS_ID_TOKEN_", "LC_ALL=", "TZ=", "GITHUB_", syncChildEnv + "="} {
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
	base := []string{"HOME=" + t.TempDir(), "LC_ALL=C", "TZ=UTC", "GITHUB_TOKEN=" + testGithubToken,
		"REARM_APIKEYID=FREEFORM__o__ord__1", "REARM_APIKEY=" + testReARMKeySecret}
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
	env = append(env, syncChildEnv+"="+string(specJSON))
	child := exec.Command(os.Args[0], "-test.run=^TestSyncGithubPropertiesChild$")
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
		if strings.Contains(s, testGithubToken) || strings.Contains(s, testReARMKeySecret) {
			t.Fatalf("a secret is printed:\n%s", res)
		}
	}
	return res
}

func childWorld(t *testing.T) (*fakeGitHub, *fakeReARM, *fakeReARMServer) {
	gh, rf := defaultWorld(t)
	return gh, rf, newFakeReARMServer(t, rf)
}

// T-432
func TestSyncChildLocalRefusals(t *testing.T) {
	gh, rf, rs := childWorld(t)
	api := "--github-api-url=" + gh.srv.URL
	cases := []struct {
		name string
		args []string
		o    syncChildOpts
		want string
	}{
		{"positional", []string{"syncgithubproperties", "--github-org", "acme", api, "extra"}, syncChildOpts{}, p("takes no arguments") + "\n"},
		{"unknown flag", []string{"syncgithubproperties", "--github-org", "acme", "--bogus"}, syncChildOpts{},
			"Error: unknown flag: --bogus\nUsage:\n"},
		{"org missing", []string{"syncgithubproperties", api}, syncChildOpts{}, p("--github-org is required") + "\n"},
		{"org malformed", []string{"syncgithubproperties", "--github-org", "-acme", api}, syncChildOpts{},
			p("--github-org must be a GitHub organization name: letters, digits and hyphens, at most 39 characters, not starting with a hyphen") + "\n"},
		{"github-url", []string{"syncgithubproperties", "--github-org", "acme", "--github-url", "ftp://x", api}, syncChildOpts{}, githubURLRefused + "\n"},
		{"github-api-url", []string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", "http://x"}, syncChildOpts{}, githubAPIURLRefused + "\n"},
		{"glob", []string{"syncgithubproperties", "--github-org", "acme", "--include-key", "[", api}, syncChildOpts{}, p(`--include-key "[" is not a valid pattern`) + "\n"},
		{"no token", []string{"syncgithubproperties", "--github-org", "acme", api}, syncChildOpts{unset: []string{"GITHUB_TOKEN"}},
			p("set the GitHub token in the environment variable GITHUB_TOKEN; it needs the organization permission Custom properties: read") + "\n"},
		{"token bytes", []string{"syncgithubproperties", "--github-org", "acme", api}, syncChildOpts{unset: []string{"GITHUB_TOKEN"}, env: []string{"GITHUB_TOKEN=ghp_a b"}},
			p("GITHUB_TOKEN holds characters no token has (only printable ASCII without spaces)") + "\n"},
		{"github-oidc", []string{"syncgithubproperties", "--github-org", "acme", api, "--auth", "github-oidc"}, syncChildOpts{},
			p("a GitHub Actions identity cannot write organization-wide properties (ReARM refuses federated callers); use an ORGANIZATION_RW key, or a FREEFORM or USER key with organization write") + "\n"},
		{"auto oidc", []string{"syncgithubproperties", "--github-org", "acme", api},
			syncChildOpts{unset: []string{"REARM_APIKEYID", "REARM_APIKEY"}, env: []string{"ACTIONS_ID_TOKEN_REQUEST_TOKEN=x", "ACTIONS_ID_TOKEN_REQUEST_URL=http://127.0.0.1:1/x"}},
			p("a GitHub Actions identity cannot write organization-wide properties (ReARM refuses federated callers); use an ORGANIZATION_RW key, or a FREEFORM or USER key with organization write") + "\n"},
	}
	for _, c := range cases {
		res := runSyncChild(t, gh, rs, c.args, c.o)
		got := res.stderr
		if c.name == "unknown flag" {
			// cobra's message and its usage block, as for every command today
			got = got[:min(len(got), len(c.want))]
		}
		if res.exit != 2 || res.stdout != "" || got != c.want {
			t.Errorf("%s: %s\nwant stderr %q", c.name, res, c.want)
		}
	}
	if n := len(gh.recorded()); n != 0 {
		t.Errorf("the fake GitHub received %d requests", n)
	}
	if n := len(rf.recorded()); n != 0 {
		t.Errorf("the fake ReARM received %d calls", n)
	}
}

// T-433: each flag set through the environment, then through a config file, never on the command line.
func TestSyncChildFlagsAreCommandLineOnly(t *testing.T) {
	type cell struct {
		name   string
		env    string
		config string
		args   func(api string) []string
		world  func(t *testing.T) (*fakeGitHub, *fakeReARM)
		check  func(t *testing.T, how string, res childResult, gh *fakeGitHub, rf *fakeReARM)
	}
	withOrg := func(api string, more ...string) []string {
		return append([]string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", api}, more...)
	}
	cells := []cell{
		{"github-org", "REARM_GITHUB_ORG=acme", "github-org: acme\n", func(api string) []string {
			return []string{"syncgithubproperties", "--github-api-url", api}
		}, defaultWorld, func(t *testing.T, how string, res childResult, gh *fakeGitHub, rf *fakeReARM) {
			if res.exit != 2 || res.stderr != p("--github-org is required")+"\n" || len(gh.recorded()) != 0 || len(rf.recorded()) != 0 {
				t.Errorf("github-org %s: %s", how, res)
			}
		}},
		{"github-api-url", "", "", func(string) []string {
			return []string{"syncgithubproperties", "--github-org", "acme"}
		}, defaultWorld, func(t *testing.T, how string, res childResult, gh *fakeGitHub, rf *fakeReARM) {
			want := p(`reading the property values of acme from GitHub failed on page 1: Get "https://api.github.com/orgs/acme/properties/values?per_page=100": test transport: api.github.com not allowed; nothing was sent to ReARM`) + "\n"
			if res.exit != 1 || res.stderr != want || len(gh.recorded()) != 0 || len(rf.recorded()) != 0 {
				t.Errorf("github-api-url %s: %s", how, res)
			}
		}},
		{"include-key", "REARM_INCLUDE_KEY=team", "include-key: [team]\n", func(api string) []string { return withOrg(api) },
			defaultWorld, func(t *testing.T, how string, res childResult, gh *fakeGitHub, rf *fakeReARM) {
				calls := rf.recorded()
				if res.exit != 0 || len(calls) == 0 {
					t.Fatalf("include-key %s: %s", how, res)
				}
				compareBatches(t, calls[:1], []recordedBatch{wantBatch(true, false, false, nil, defaultEntries...)})
			}},
		{"dry-run", "REARM_DRY_RUN=true", "dry-run: true\n", func(api string) []string { return withOrg(api) },
			defaultWorld, func(t *testing.T, how string, res childResult, gh *fakeGitHub, rf *fakeReARM) {
				calls := rf.recorded()
				if res.exit != 0 || len(calls) != 3 || *calls[2].DryRun {
					t.Errorf("dry-run %s: %s", how, res)
				}
			}},
		{"allow-mass-clear", "REARM_ALLOW_MASS_CLEAR=true", "allow-mass-clear: true\n", func(api string) []string { return withOrg(api) },
			func(t *testing.T) (*fakeGitHub, *fakeReARM) { gh, rf, _ := guardWorld(t, nil); return gh, rf },
			func(t *testing.T, how string, res childResult, gh *fakeGitHub, rf *fakeReARM) {
				guard := p("this run would clear 11 of the 100 ORG_SYNC sets under github.com/acme/ (more than 10, or more than 20%); nothing was sent; pass --allow-mass-clear to clear them")
				if res.exit != 2 || !strings.HasPrefix(res.stderr, guard+"\n") {
					t.Errorf("allow-mass-clear %s: %s", how, res)
				}
			}},
		{"github-url", "REARM_GITHUB_URL=https://ghe.example.com", "github-url: https://ghe.example.com\n", func(api string) []string { return withOrg(api) },
			defaultWorld, func(t *testing.T, how string, res childResult, gh *fakeGitHub, rf *fakeReARM) {
				calls := rf.recorded()
				if res.exit != 0 || len(calls) == 0 {
					t.Fatalf("github-url %s: %s", how, res)
				}
				for _, e := range calls[0].Entries {
					if !strings.HasPrefix(e.VcsUri, "github.com/") {
						t.Errorf("github-url %s: sent %s", how, e.VcsUri)
					}
				}
			}},
	}
	for _, c := range cells {
		for _, how := range []string{"environment", "config file"} {
			gh, rf := c.world(t)
			rs := newFakeReARMServer(t, rf)
			env, config := c.env, c.config
			if c.name == "github-api-url" {
				env, config = "REARM_GITHUB_API_URL="+gh.srv.URL, "github-api-url: "+gh.srv.URL+"\n"
			}
			args := c.args(gh.srv.URL)
			o := syncChildOpts{}
			if how == "environment" {
				// bindFlags reads the rearm_ spelling of a dashed flag; the REARM_ one is set too
				o.env = []string{env, envPrefix + strings.TrimPrefix(env, "REARM")}
			} else {
				cfg := filepath.Join(t.TempDir(), "rearm.yaml")
				if err := os.WriteFile(cfg, []byte(config), 0o600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--config", cfg)
			}
			res := runSyncChild(t, gh, rs, args, o)
			c.check(t, how, res, gh, rf)
		}
	}
}

// T-442: the six existing --dry-run flags keep REARM_DRY_RUN and the config key; this command's does not.
func TestSyncDryRunExclusionIsByAnnotation(t *testing.T) {
	cmds := map[string]*cobra.Command{
		"agent board apply": agentBoardApplyCmd, "apikeys apply": apiKeyApplyCmd, "agent doc publish": agentDocPublishCmd,
		"agent session usage": agentSessionUsageCmd, "agent claude usage": agentClaudeUsageCmd, "boards apply": boardsApplyCmd,
		"syncgithubproperties": syncGithubPropertiesCmd,
	}
	t.Setenv("HOME", t.TempDir())
	oldCfg := cfgFile
	t.Cleanup(func() { cfgFile = oldCfg })
	cfg := filepath.Join(t.TempDir(), "rearm.yaml")
	if err := os.WriteFile(cfg, []byte("dry-run: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reset := func(c *cobra.Command) {
		f := c.Flags().Lookup("dry-run")
		_ = f.Value.Set("false")
		f.Changed = false
	}
	for name, c := range cmds {
		want := name != "syncgithubproperties"
		for _, how := range []string{"environment", "config file"} {
			reset(c)
			if how == "environment" {
				cfgFile = ""
				// bindFlags reads the rearm_ spelling of a dashed flag; the REARM_ one is set too
				t.Setenv("REARM_DRY_RUN", "true")
				t.Setenv(envPrefix+"_DRY_RUN", "true")
			} else {
				cfgFile = cfg
				os.Unsetenv("REARM_DRY_RUN")
				os.Unsetenv(envPrefix + "_DRY_RUN")
			}
			initConfig(c)
			if got := c.Flags().Lookup("dry-run").Value.String() == "true"; got != want {
				t.Errorf("%s through the %s: dry-run %v, want %v", name, how, got, want)
			}
			reset(c)
		}
	}
}

// T-434
func TestSyncChildDebugPrintsNoSecret(t *testing.T) {
	gh, _, rs := childWorld(t)
	args := []string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", gh.srv.URL, "--debug", "true"}
	res := runSyncChild(t, gh, rs, args, syncChildOpts{})
	if res.exit != 0 || !strings.Contains(res.stderr, p("GET "+gh.srv.URL+"/orgs/acme/properties/values?per_page=100: 200")+"\n") {
		t.Fatalf("%s", res)
	}

	gh = newFakeGitHub(t, ghAnswer{status: 401, body: `{"message":"Bad credentials"}`})
	res = runSyncChild(t, gh, rs, []string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", gh.srv.URL, "--debug", "true"}, syncChildOpts{})
	if res.exit != 1 || !strings.Contains(res.stderr, p("GET "+gh.srv.URL+"/orgs/acme/properties/values?per_page=100: 401")+"\n") {
		t.Fatalf("%s", res)
	}

	gh = newFakeGitHub(t, ghAnswer{body: ghPageBody(t, ghRepoJSON(1, "acme/a"))}, ghAnswer{close: true}, ghAnswer{body: "[]"})
	res = runSyncChild(t, gh, rs, []string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", gh.srv.URL, "--debug", "true"}, syncChildOpts{})
	if res.exit != 1 || !strings.Contains(res.stderr, p("GET "+gh.srv.URL+"/orgs/acme/properties/values?per_page=100&page=2: no answer")+"\n") {
		t.Fatalf("%s", res)
	}
}

// T-435
func TestSyncChildOutputAndHelp(t *testing.T) {
	gh, rf, rs := childWorld(t)
	res := runSyncChild(t, gh, rs, []string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", gh.srv.URL}, syncChildOpts{})
	if res.exit != 0 || len(rf.recorded()) != 3 {
		t.Fatalf("%s", res)
	}
	gh2, rf2 := defaultWorld(t)
	in := runSync(t, syncTestOpts(gh2), gh2, rf2)
	if res.stdout != in.stdout || !strings.HasSuffix(res.stdout, "}\n") || strings.HasSuffix(res.stdout, "\n\n") {
		t.Fatalf("child stdout differs from the in-process run\nchild %q\nin    %q", res.stdout, in.stdout)
	}
	var doc syncJSON
	dec := json.NewDecoder(strings.NewReader(res.stdout))
	if err := dec.Decode(&doc); err != nil || dec.More() {
		t.Fatalf("not one JSON document: %v", err)
	}

	help := runSyncChild(t, nil, nil, []string{"syncgithubproperties", "--help"}, syncChildOpts{})
	const long = `Reads the custom property values of every repository of a GitHub organization
(GET /orgs/{org}/properties/values) and replaces each registered repository's
ORG_SYNC property set in ReARM. Run it from one scheduled job per GitHub
organization: a run lists, and counts for the guard, only the sets stored
under its own <host>/<org>/.

The GitHub token is read from the environment variable GITHUB_TOKEN only. A
fine-grained token needs the organization permission Custom properties: read
and nothing else.

The ReARM credential needs organization-wide write: an ORGANIZATION_RW key, or a
FREEFORM or USER key with READ_WRITE or ADMIN on the organization. Keep that key
to this one sync job: anything that holds it writes the ORG_SYNC source that
property patterns trust. Give the API key secret in REARM_APIKEY, never with
--apikey.

A repository with no property value is sent with none, which clears its set. A
repository missing from the read is never changed; it is listed so an
organization admin can clear it in ReARM. A run that would clear more than 10
sets, or more than 20% of those under <host>/<org>/, is refused unless
--allow-mass-clear is given; so is an --include-key that matches no property.
--dry-run writes nothing and prints what would change.

The flags of this command are read from the command line only, never from the
environment or a config file.

The output lists every repository with its properties. Run the job from a
private repository whose run logs only the organization's admins can read,
never from a public one.

Exit codes: 0 when every repository was changed, unchanged or is not
registered in ReARM; 1 on a GitHub or ReARM error, or when a repository was
refused, not sent or may or may not have been written; 2 when the run was
refused before anything was sent.`
	if help.exit != 0 || !strings.HasPrefix(help.stdout, long+"\n\nUsage:") {
		t.Fatalf("help:\n%s", help)
	}
	if !reflect.DeepEqual(strings.Count(help.stdout, "GITHUB_TOKEN"), 1) {
		t.Fatalf("help names GITHUB_TOKEN %d times", strings.Count(help.stdout, "GITHUB_TOKEN"))
	}
	// T-5005
	if n := strings.Count(help.stdout, "REARM_APIKEY"); n != 1 {
		t.Fatalf("help names REARM_APIKEY %d times", n)
	}
}

// CPROP-59: the fake server stores the first real page (the fake records it) and then drops the
// connection without an answer; a 503 after storing it, likewise. The page may or may not have been
// written, it is sent once (client-go never sends a mutation again), and the run exits 1.
func TestSyncChildRealPageStoredAnswerDropped(t *testing.T) {
	for _, status := range []int{0, 503} {
		gh, rf := defaultWorld(t)
		rs := newFakeReARMServer(t, rf)
		inner := rs.srv.Config.Handler
		rs.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == rearm.TokenPath || !strings.Contains(peekBody(r), `"dryRun":false`) {
				inner.ServeHTTP(w, r)
				return
			}
			inner.ServeHTTP(httptest.NewRecorder(), r) // stored, answer thrown away
			if status != 0 {
				w.WriteHeader(status)
				return
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		})
		res := runSyncChild(t, gh, rs, []string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", gh.srv.URL}, syncChildOpts{})
		real := 0
		for _, c := range rf.recorded() {
			if !*c.DryRun {
				real++
			}
		}
		var doc syncJSON
		_ = json.Unmarshal([]byte(res.stdout), &doc)
		lines := strings.Split(strings.TrimSuffix(res.stderr, "\n"), "\n")
		if res.exit != 1 || real != 1 || doc.Result != syncResultFailed || doc.Error == nil ||
			!strings.HasPrefix(*doc.Error, "page 1 of 1 failed: ") || !strings.HasSuffix(*doc.Error, "; it may or may not have been written; running again is safe") ||
			doc.Counts != (syncCounts{Read: 4, Unknown: 4}) || doc.ClearedSets != 0 || doc.ClearedSetsUnknown != 1 || lines[0] != p(*doc.Error) {
			t.Fatalf("status %d: %d real calls\n%s", status, real, res)
		}
		for _, r := range doc.Repositories {
			if r.Outcome != outcomeUnknown {
				t.Fatalf("status %d: %+v", status, r)
			}
		}
	}
}

// peekBody reads the request body and puts it back.
func peekBody(r *http.Request) string {
	b, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(b))
	return string(b)
}
