package cmd

// The GitHub reader of syncgithubproperties against the fake GitHub (task CPROP-17, design CPROP-4
// round 5 section 4.3), always through the production-built client with githubRootCAs set.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func readFailLine(page int, cause string) string {
	return p(fmt.Sprintf("reading the property values of acme from GitHub failed on page %d: %s; nothing was sent to ReARM", page, cause))
}

// assertReadFailed: exit 1, the one line, no batch call, nothing on stdout.
func assertReadFailed(t *testing.T, name string, out syncOutcome, line string) {
	t.Helper()
	if out.exit != 1 || out.stdout != "" || len(out.rf.recorded()) != 0 || !reflect.DeepEqual(out.lines(), []string{line}) {
		t.Errorf("%s: want exit 1 and %q, no call\ngot %s\ncalls %d", name, line, out, len(out.rf.recorded()))
	}
}

func hundredRepos(t *testing.T, from int64, n int) string {
	var repos []map[string]any
	for i := int64(0); i < int64(n); i++ {
		repos = append(repos, ghRepoJSON(from+i, fmt.Sprintf("acme/r%05d", from+i), ghProp{"team", "t"}))
	}
	return ghPageBody(t, repos...)
}

// T-412
func TestGithubReadFollowsNextLinks(t *testing.T) {
	gh := newFakeGitHub(t,
		ghAnswer{body: hundredRepos(t, 300, 100)},
		ghAnswer{body: hundredRepos(t, 100, 100)},
		ghAnswer{body: hundredRepos(t, 200, 7)})
	trustFakeGitHub(t, gh.srv)
	repos, err := githubReader{apiURL: gh.srv.URL, org: "acme", token: testGithubToken, now: syncTestNow}.read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantURIs := []string{"/orgs/acme/properties/values?per_page=100", "/orgs/acme/properties/values?per_page=100&page=2",
		"/orgs/acme/properties/values?per_page=100&page=3"}
	if got := gh.uris(); !reflect.DeepEqual(got, wantURIs) {
		t.Fatalf("requests %q", got)
	}
	for _, r := range gh.recorded() {
		h := r.Headers
		if h.Get("Authorization") != "Bearer "+testGithubToken || h.Get("Accept") != "application/vnd.github+json" ||
			h.Get("X-GitHub-Api-Version") != "2022-11-28" || h.Get("User-Agent") != "ReARM CLI" {
			t.Fatalf("headers %v", h)
		}
	}
	var names, want []string
	for _, r := range repos {
		names = append(names, r.FullName)
	}
	for _, block := range [][2]int{{100, 100}, {200, 7}, {300, 100}} {
		for i := block[0]; i < block[0]+block[1]; i++ {
			want = append(want, fmt.Sprintf("acme/r%05d", i))
		}
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("repositories %d, not the sorted 207", len(names))
	}

	// one-field cell: no rel="next" on page 1 stops after page 1
	gh2 := newFakeGitHub(t,
		ghAnswer{body: hundredRepos(t, 300, 100), link: fmt.Sprintf(`<%s/orgs/acme/properties/values?per_page=100&page=2>; rel="last"`, "https://x")},
		ghAnswer{body: hundredRepos(t, 100, 100)})
	trustFakeGitHub(t, gh2.srv)
	repos, err = githubReader{apiURL: gh2.srv.URL, org: "acme", token: testGithubToken}.read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	names = nil
	for _, r := range repos {
		names = append(names, r.FullName)
	}
	if !reflect.DeepEqual(names, want[107:]) || len(gh2.recorded()) != 1 {
		t.Fatalf("got %d repositories after %d requests", len(names), len(gh2.recorded()))
	}
}

// T-413
func TestGithubReadFailures(t *testing.T) {
	ok := ghAnswer{body: ghPageBody(t, ghRepoJSON(1, "acme/a"))}
	last := ghAnswer{body: ghPageBody(t, ghRepoJSON(3, "acme/c"))}
	noAccess := "the token needs Custom properties: read on the organization, or the organization does not exist"
	cases := []struct {
		name  string
		page2 ghAnswer
		cause func(gh *fakeGitHub) string
	}{
		{"500", ghAnswer{status: 500, body: "oops"}, func(*fakeGitHub) string { return "status 500" }},
		// M-25 kill: 400 is not a redirect status (the redirect range is 300-399)
		{"400", ghAnswer{status: 400, body: "bad"}, func(*fakeGitHub) string { return "status 400" }},
		// M-27 kill: x-ratelimit-reset of "0" is not a usable epoch second; the Retry-After fallback is used
		{"403 rate reset 0", ghAnswer{status: 403, headers: map[string]string{"x-ratelimit-remaining": "0", "x-ratelimit-reset": "0", "Retry-After": "5"}, body: ""},
			func(*fakeGitHub) string { return "rate limited until 2026-12-24T12:00:05Z" }},
		// M-28 kill: a body of exactly githubMaxBodyBytes is not "over 16 MiB" (it is valid JSON, an
		// object padded to the exact byte count, so a correct read falls through to "not an array";
		// the off-by-one mutant would instead report "over 16 MiB")
		{"exactly 16 MiB", ghAnswer{body: "{" + strings.Repeat(" ", githubMaxBodyBytes-2) + "}"}, func(*fakeGitHub) string { return "not the expected list (the body is not an array)" }},
		{"401", ghAnswer{status: 401, body: `{"message":"Bad credentials"}`}, func(*fakeGitHub) string { return "token not valid (401): Bad credentials" }},
		{"403 message", ghAnswer{status: 403, body: `{"message":"Resource not accessible by personal access token"}`},
			func(*fakeGitHub) string {
				return "no access (403): " + noAccess + ": Resource not accessible by personal access token"
			}},
		{"404", ghAnswer{status: 404, body: ""}, func(*fakeGitHub) string { return "no access (404): " + noAccess }},
		{"403 rate", ghAnswer{status: 403, headers: map[string]string{"x-ratelimit-remaining": "0", "x-ratelimit-reset": "1798200000"}, body: `{"message":"API rate limit exceeded"}`},
			func(*fakeGitHub) string { return "rate limited until 2026-12-25T12:00:00Z: API rate limit exceeded" }},
		{"429", ghAnswer{status: 429, headers: map[string]string{"Retry-After": "60"}}, func(*fakeGitHub) string { return "rate limited until 2026-12-24T12:01:00Z" }},
		{"301", ghAnswer{status: 301, headers: map[string]string{"Location": "/orgs/acme-renamed/properties/values"}},
			func(*fakeGitHub) string { return "redirect (301): is the organization renamed?" }},
		{"object", ghAnswer{body: `{"message":"x"}`}, func(*fakeGitHub) string { return "not the expected list (the body is not an array)" }},
		{"cut", ghAnswer{body: `[{"repository_id":2,"repos`}, func(*fakeGitHub) string { return "not the expected list (the body is not JSON)" }},
		{"17 MiB", ghAnswer{body: "[" + strings.Repeat(" ", 17<<20) + "]"}, func(*fakeGitHub) string { return "not the expected list (the body is over 16 MiB)" }},
		{"closed", ghAnswer{close: true}, func(gh *fakeGitHub) string {
			return fmt.Sprintf(`Get "%s/orgs/acme/properties/values?per_page=100&page=2": EOF`, gh.srv.URL)
		}},
	}
	for _, c := range cases {
		gh := newFakeGitHub(t, ok, c.page2, last)
		out := runSync(t, syncTestOpts(gh), gh, newFakeReARM())
		assertReadFailed(t, c.name, out, readFailLine(2, c.cause(gh)))
		for _, u := range gh.uris() {
			if strings.Contains(u, "acme-renamed") {
				t.Errorf("%s: the redirect was followed: %s", c.name, u)
			}
		}
	}
}

// T-414
func TestGithubReadValidatesElements(t *testing.T) {
	notOrg := "repository_full_name is not a repository of the organization"
	badName := "repository_full_name has a name GitHub does not give"
	badValue := "properties[0].value is not a string, null or an array of strings"
	withValue := func(v string) string {
		return `[{"repository_id":1,"repository_full_name":"acme/x","properties":[{"property_name":"k","value":` + v + `}]}]`
	}
	named := func(full string) string {
		return `[{"repository_id":1,"repository_full_name":"` + full + `","properties":[]}]`
	}
	cases := []struct{ body, what string }{
		{`[{"repository_id":0,"repository_full_name":"acme/x","properties":[]}]`, "repository_id is not a positive integer"},
		{`[{"repository_id":"1","repository_full_name":"acme/x","properties":[]}]`, "repository_id is not a positive integer"},
		{named("other/x"), notOrg},
		{named("acme/../x"), badName},
		{named("acme/x/y"), badName},
		{named("acme/.."), badName},
		{named("acme/x.git"), badName},
		{named("acme/x.GIT"), badName},
		{named("acme/.git"), badName},
		{named("ACME/x"), ""},
		{named("acme/x.gitx"), ""},
		{withValue("5"), badValue},
		{withValue(`{"a":1}`), badValue},
		{withValue(`["a", null]`), badValue},
		{`[{"repository_id":1,"repository_full_name":"acme/x","properties":[{"property_name":"","value":"v"}]}]`, "properties[0].property_name is not a non-empty string"},
		{`[{"repository_id":1,"repository_full_name":"acme/x"}]`, "properties is not an array"},
	}
	for _, c := range cases {
		gh := newFakeGitHub(t, ghAnswer{body: c.body})
		out := runSync(t, syncTestOpts(gh), gh, newFakeReARM())
		if c.what == "" {
			if out.exit != 0 || len(out.rf.recorded()) != 3 {
				t.Errorf("%s refused: %s", c.body, out)
			}
			continue
		}
		assertReadFailed(t, c.body, out, readFailLine(1, "not the expected list (element 0: "+c.what+")"))
	}
}

// T-415
func TestGithubReadNextLinkRules(t *testing.T) {
	other := httptest.NewTLSServer(http.NotFoundHandler())
	defer other.Close()
	otherHits := 0
	other.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { otherHits++ })
	page1 := ghPageBody(t, ghRepoJSON(1, "acme/a"))
	page2 := ghAnswer{body: ghPageBody(t, ghRepoJSON(2, "acme/b"))}
	gh := newFakeGitHub(t)
	sameHostHTTP := strings.Replace(gh.srv.URL, "https://", "http://", 1)
	otherHost := fmt.Sprintf("https://example.com:%d", other.Listener.Addr().(*net.TCPAddr).Port)
	oldDial := githubDialContext
	t.Cleanup(func() { githubDialContext = oldDial })
	githubDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "example.com:") {
			addr = other.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	for _, base := range []string{otherHost, other.URL, sameHostHTTP} {
		gh.pages = []ghAnswer{{body: page1, link: `<` + base + `/orgs/acme/properties/values?per_page=100&page=2>; rel="next"`}, page2}
		gh.requests = nil
		out := runSync(t, syncTestOpts(gh), gh, newFakeReARM())
		assertReadFailed(t, base, out, readFailLine(2, "next-page link off the API"))
	}
	if otherHits != 0 {
		t.Errorf("the other server received %d requests", otherHits)
	}

	many := make([]ghAnswer, 1001)
	for i := range many {
		many[i] = ghAnswer{body: "[]"}
	}
	gh.pages, gh.requests = many, nil
	out := runSync(t, syncTestOpts(gh), gh, newFakeReARM())
	assertReadFailed(t, "1001 pages", out, readFailLine(1001, "too many pages"))
	if n := len(gh.recorded()); n != 1000 {
		t.Errorf("%d pages read", n)
	}
}

// T-416
func TestGithubReadRepeatedRepository(t *testing.T) {
	same := ghRepoJSON(5, "acme/x", ghProp{"team", "core"})
	gh := newFakeGitHub(t, ghAnswer{body: ghPageBody(t, same)}, ghAnswer{body: ghPageBody(t, same)})
	out := runSync(t, syncTestOpts(gh), gh, newFakeReARM())
	calls := out.rf.recorded()
	if out.exit != 0 || len(calls) != 3 || len(calls[0].Entries) != 1 || len(calls[2].Entries) != 1 {
		t.Fatalf("a repeated identical repository is not kept once: %s", out)
	}
	changed := ghRepoJSON(5, "acme/x", ghProp{"team", "web"})
	gh = newFakeGitHub(t, ghAnswer{body: ghPageBody(t, same)}, ghAnswer{body: ghPageBody(t, changed)})
	out = runSync(t, syncTestOpts(gh), gh, newFakeReARM())
	assertReadFailed(t, "changed", out, readFailLine(2, "the organization changed during the read; run again"))
}

// T-444 (read side)
func TestGithubReadNamesEqualIgnoringCase(t *testing.T) {
	gh := newFakeGitHub(t, ghAnswer{body: ghPageBody(t, ghRepoJSON(7, "acme/Widget"))}, ghAnswer{body: ghPageBody(t, ghRepoJSON(8, "acme/widget"))})
	out := runSync(t, syncTestOpts(gh), gh, newFakeReARM())
	assertReadFailed(t, "case", out, readFailLine(2, "the organization changed during the read; run again"))

	gh = newFakeGitHub(t, ghAnswer{body: ghPageBody(t, ghRepoJSON(7, "acme/widget"))}, ghAnswer{body: ghPageBody(t, ghRepoJSON(8, "acme/widget2"))})
	out = runSync(t, syncTestOpts(gh), gh, newFakeReARM())
	if out.exit != 0 || len(out.rf.recorded()) != 3 {
		t.Fatalf("distinct names refused: %s", out)
	}
}
