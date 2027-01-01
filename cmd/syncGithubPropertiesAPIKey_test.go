package cmd

// Tests of syncgithubproperties refusing the API key secret on its command line (task CPROP-51,
// design CPROP-50 round 1 section 4): T-5001 to T-5004 and T-5007. The child cases use the rig of
// syncGithubPropertiesChild_test.go, which scans every output for the key secret.

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// the refusal as the design spells it, written out rather than read from the constant
const syncKeyOnCommandLineLine = "syncgithubproperties: give the API key secret in the environment variable REARM_APIKEY (or REARM_API_KEY), not with --apikey: a command line shows in process lists and CI logs; nothing was sent\n"

// T-5001
func TestSyncChildKeyOnCommandLineRefused(t *testing.T) {
	s := testReARMKeySecret
	cases := []struct {
		name string
		args func(api string) []string
		o    syncChildOpts
	}{
		{"-k before the command", func(api string) []string {
			return []string{"-k", s, "syncgithubproperties", "--github-org", "acme", api}
		}, syncChildOpts{unset: []string{"REARM_APIKEY"}}},
		{"-k after the flags", func(api string) []string {
			return []string{"syncgithubproperties", "--github-org", "acme", api, "-k", s}
		}, syncChildOpts{unset: []string{"REARM_APIKEY"}}},
		{"-kX", func(api string) []string {
			return []string{"syncgithubproperties", "--github-org", "acme", api, "-k" + s}
		}, syncChildOpts{unset: []string{"REARM_APIKEY"}}},
		{"-k=X", func(api string) []string {
			return []string{"syncgithubproperties", "--github-org", "acme", api, "-k=" + s}
		}, syncChildOpts{unset: []string{"REARM_APIKEY"}}},
		{"--apikey X", func(api string) []string {
			return []string{"syncgithubproperties", "--apikey", s, "--github-org", "acme", api}
		}, syncChildOpts{unset: []string{"REARM_APIKEY"}}},
		{"--apikey=X", func(api string) []string {
			return []string{"syncgithubproperties", "--github-org", "acme", api, "--apikey=" + s}
		}, syncChildOpts{unset: []string{"REARM_APIKEY"}}},
		{"--apikey= empty, REARM_APIKEY set", func(api string) []string {
			return []string{"syncgithubproperties", "--github-org", "acme", api, "--apikey="}
		}, syncChildOpts{}},
		{"--apikey X and REARM_APIKEY", func(api string) []string {
			return []string{"syncgithubproperties", "--apikey", s, "--github-org", "acme", api}
		}, syncChildOpts{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gh, rf, rs := childWorld(t)
			res := runSyncChild(t, gh, rs, c.args("--github-api-url="+gh.srv.URL), c.o)
			if res.exit != 2 || res.stdout != "" || res.stderr != syncKeyOnCommandLineLine {
				t.Errorf("%s\nwant stderr %q", res, syncKeyOnCommandLineLine)
			}
			if n := len(gh.recorded()); n != 0 {
				t.Errorf("the fake GitHub received %d requests", n)
			}
			if n := len(rf.recorded()); n != 0 {
				t.Errorf("the fake ReARM received %d calls", n)
			}
			rs.mu.Lock()
			defer rs.mu.Unlock()
			if len(rs.bodies) != 0 {
				t.Errorf("ReARM received HTTP requests: %q", rs.bodies)
			}
		})
	}
}

// syncChildBasicAuth is the Authorization the child sends with the rig's key id and secret.
func syncChildBasicAuth() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("FREEFORM__o__ord__1:"+testReARMKeySecret))
}

func assertSyncChildUsedKey(t *testing.T, how string, res childResult, rf *fakeReARM, rs *fakeReARMServer) {
	t.Helper()
	if res.exit != 0 || len(rf.recorded()) != 3 {
		t.Fatalf("%s: %s\n%d calls", how, res, len(rf.recorded()))
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if len(rs.auths) == 0 {
		t.Fatalf("%s: no request recorded", how)
	}
	for i, a := range rs.auths {
		if a != syncChildBasicAuth() {
			t.Errorf("%s: request %d went with another credential", how, i)
		}
	}
}

// T-5002
func TestSyncChildKeyFromEnvironmentAccepted(t *testing.T) {
	for _, c := range []struct {
		name string
		o    syncChildOpts
	}{
		{"REARM_APIKEY", syncChildOpts{}},
		{"REARM_API_KEY", syncChildOpts{unset: []string{"REARM_APIKEY"}, env: []string{"REARM_API_KEY=" + testReARMKeySecret}}},
	} {
		gh, rf, rs := childWorld(t)
		res := runSyncChild(t, gh, rs, []string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", gh.srv.URL}, c.o)
		assertSyncChildUsedKey(t, c.name, res, rf, rs)
	}
}

// T-5003
func TestSyncChildKeyFromConfigFileAccepted(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(cfg, []byte("apikey: "+testReARMKeySecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gh, rf, rs := childWorld(t)
	res := runSyncChild(t, gh, rs, []string{"syncgithubproperties", "--github-org", "acme", "--github-api-url", gh.srv.URL, "--config", cfg},
		syncChildOpts{unset: []string{"REARM_APIKEY"}})
	assertSyncChildUsedKey(t, "config file", res, rf, rs)
}

// T-5004: the key line comes right after the argument check and before every other check.
func TestSyncKeyOnCommandLineCheckOrder(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(o *syncOpts)
		want   string
	}{
		{"only the key", func(o *syncOpts) {}, syncKeyOnCommandLineLine},
		{"no org", func(o *syncOpts) { o.GithubOrg = "" }, syncKeyOnCommandLineLine},
		{"no token", func(o *syncOpts) { o.Token = "" }, syncKeyOnCommandLineLine},
		{"an argument", func(o *syncOpts) { o.Args = []string{"extra"} }, p("takes no arguments") + "\n"},
	} {
		gh, rf := defaultWorld(t)
		o := syncTestOpts(gh)
		o.APIKeyOnCommandLine = true
		c.change(&o)
		out := runSync(t, o, gh, rf)
		if out.exit != 2 || out.stdout != "" || out.stderr != c.want {
			t.Errorf("%s: %s\nwant stderr %q", c.name, out, c.want)
		}
		if len(gh.recorded()) != 0 || len(rf.recorded()) != 0 {
			t.Errorf("%s: %d GitHub requests, %d ReARM calls", c.name, len(gh.recorded()), len(rf.recorded()))
		}
	}
}

// T-5007: the check and the message exist once, in the shared file, and both commands use the hook.
func TestAPIKeyOnCommandLineSharedOnce(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	where := map[string][]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range []string{`Changed("apikey")`, "not with --apikey: a command line"} {
			for i := strings.Count(string(b), needle); i > 0; i-- {
				where[needle] = append(where[needle], f)
			}
		}
	}
	for _, needle := range []string{`Changed("apikey")`, "not with --apikey: a command line"} {
		if got := where[needle]; len(got) != 1 || got[0] != "apiKeyOnCommandLine.go" {
			t.Errorf("%q is in %q, want once in apiKeyOnCommandLine.go", needle, got)
		}
	}
	hook := regexp.MustCompile(`PersistentPreRun:\s*preRunRecordingAPIKey\(&\w+\)`)
	for _, f := range []string{"setProperties.go", "syncGithubProperties.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(hook.FindAll(b, -1)); n != 1 || strings.Count(string(b), "PersistentPreRun") != 1 {
			t.Errorf("%s: %d preRunRecordingAPIKey hooks, want its one PersistentPreRun to be it", f, n)
		}
	}
}
