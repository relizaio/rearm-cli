package cmd

// Pure functions of syncgithubproperties (task CPROP-17, design CPROP-4 round 5 section 4.2, and T-446).

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
)

// T-404
func TestVcsUriFor(t *testing.T) {
	cases := []struct{ url, full, want string }{
		{githubDefaultURL, "Acme/Widget", "github.com/Acme/Widget"},
		{"https://GHE.Example.com/", "acme/svc", "ghe.example.com/acme/svc"},
		{"https://ghe.example.com:443", "acme/svc", "ghe.example.com/acme/svc"},
		{"https://ghe.example.com:8443", "acme/svc", "ghe.example.com:8443/acme/svc"},
		{"http://ghe.internal", "acme/svc", "ghe.internal/acme/svc"},
		{"https://github.com/", "Acme/Widget", "github.com/Acme/Widget"},
		{"HTTPS://github.com", "Acme/Widget", "github.com/Acme/Widget"},
		{"http://ghe.internal:80", "acme/svc", "ghe.internal/acme/svc"},
	}
	for _, c := range cases {
		if got := vcsUriFor(c.url, c.full); got != c.want {
			t.Errorf("vcsUriFor(%q, %q) = %q, want %q", c.url, c.full, got, c.want)
		}
	}
	// one-field cell: a kept default port would differ
	if vcsUriFor("https://ghe.example.com:443", "acme/svc") == "ghe.example.com:443/acme/svc" {
		t.Error("the default port is dropped")
	}
}

const (
	githubURLRefused    = "syncgithubproperties: --github-url must be an http or https URL with no path, query or credentials"
	githubAPIURLRefused = "syncgithubproperties: --github-api-url must be an https URL with no query or credentials"
)

// T-405: through the run's local checks, so the exact refusal line is compared.
func TestGithubURLRules(t *testing.T) {
	check := func(githubURL, apiURL string, apiSet bool) (string, string) {
		o := syncTestOpts(nil)
		o.GithubURL, o.GithubAPIURL, o.GithubAPIURLSet = githubURL, apiURL, apiSet
		var stderr strings.Builder
		r := &syncRun{o: o, d: syncDeps{Stderr: &stderr}}
		api, _ := r.localChecks()
		return api, strings.TrimSuffix(stderr.String(), "\n")
	}
	accepted := []struct {
		githubURL, apiURL string
		apiSet            bool
		want              string
	}{
		{githubDefaultURL, "", false, "https://api.github.com"},
		{"https://ghe.x.com", "", false, "https://ghe.x.com/api/v3"},
		{"http://ghe.x.com", "", false, "https://ghe.x.com/api/v3"},
		{githubDefaultURL, "https://ghe.x.com/api/v3/", true, "https://ghe.x.com/api/v3"},
		{githubDefaultURL, "https://api.ghe.x.com", true, "https://api.ghe.x.com"},
	}
	for _, c := range accepted {
		api, line := check(c.githubURL, c.apiURL, c.apiSet)
		if api != c.want || line != "" {
			t.Errorf("%q %q: got %q, %q; want %q accepted", c.githubURL, c.apiURL, api, line, c.want)
		}
	}
	for _, bad := range []string{"ftp://x", "https://u:p@x", "https://x?a=1", "https://x#f", "https://x/path", "x.com", ""} {
		if _, line := check(bad, "", false); line != githubURLRefused {
			t.Errorf("--github-url %q: got %q", bad, line)
		}
	}
	for _, bad := range []string{"ftp://x", "https://u:p@x", "https://x?a=1", "https://x#f", "http://x", "x.com", ""} {
		if _, line := check(githubDefaultURL, bad, true); line != githubAPIURLRefused {
			t.Errorf("--github-api-url %q: got %q", bad, line)
		}
	}
	// one-field cell: an api path is kept, not dropped
	if api, _ := check(githubDefaultURL, "https://x/p/q", true); api != "https://x/p/q" {
		t.Errorf("the api path is kept: %q", api)
	}
}

// T-406
func TestGithubOrgRule(t *testing.T) {
	malformed := "syncgithubproperties: --github-org must be a GitHub organization name: letters, digits and hyphens, at most 39 characters, not starting with a hyphen"
	cases := []struct{ org, want string }{
		{"acme", ""},
		{"a", ""},
		{strings.Repeat("a", 39), ""},
		{strings.Repeat("a", 40), malformed},
		{"-acme", malformed},
		{"ac_me", malformed},
		{"acme/x", malformed},
		{"ac%2fme", malformed},
		{"", "syncgithubproperties: --github-org is required"},
	}
	for _, c := range cases {
		o := syncTestOpts(nil)
		o.GithubOrg = c.org
		var stderr strings.Builder
		r := &syncRun{o: o, d: syncDeps{Stderr: &stderr}}
		_, ok := r.localChecks()
		if got := strings.TrimSuffix(stderr.String(), "\n"); got != c.want || ok != (c.want == "") {
			t.Errorf("--github-org %q: got %q (ok %v), want %q", c.org, got, ok, c.want)
		}
	}
}

func props(pairs ...string) []*rearm.RepositoryPropertyInput {
	out := []*rearm.RepositoryPropertyInput{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, &rearm.RepositoryPropertyInput{Key: pairs[i], Value: pairs[i+1]})
	}
	return out
}

// T-407
func TestBuildEntries(t *testing.T) {
	str := func(n, v string) githubProperty { return githubProperty{Name: n, Kind: githubValueString, String: v} }
	repo := func(ps ...githubProperty) githubRepo { return githubRepo{ID: 1, FullName: "acme/x", Properties: ps} }
	cases := []struct {
		name  string
		repo  githubRepo
		globs []string
		want  []*rearm.RepositoryPropertyInput
	}{
		{"string", repo(str("k", "s")), nil, props("k", "s")},
		{"multi_select", repo(githubProperty{Name: "lang", Kind: githubValueArray, Array: []string{"java", "ts"}}), nil, props("lang", "java", "lang", "ts")},
		{"null", repo(githubProperty{Name: "k", Kind: githubValueNull}), nil, props()},
		{"empty array", repo(githubProperty{Name: "k", Kind: githubValueArray, Array: []string{}}), nil, props()},
		{"no properties", githubRepo{ID: 1, FullName: "acme/x"}, nil, props()},
		{"globs", repo(str("team", "a"), str("tier", "b"), str("tier_x", "c"), str("owner", "d")), []string{"team", "tier*"}, props("team", "a", "tier", "b", "tier_x", "c")},
		{"case-sensitive", repo(str("team", "a")), []string{"Team"}, props()},
	}
	for _, c := range cases {
		got := buildEntries(c.repo, c.globs)
		if got == nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// T-408
func TestMassClearExceeded(t *testing.T) {
	cases := []struct {
		c, s int
		want bool
	}{{0, 0, false}, {0, 1, false}, {1, 4, true}, {1, 5, false}, {2, 5, true}, {8, 40, false}, {9, 40, true},
		{10, 50, false}, {11, 50, true}, {10, 100, false}, {11, 100, true}, {11, 1000, true}}
	for _, c := range cases {
		if got := massClearExceeded(c.c, c.s); got != c.want {
			t.Errorf("massClearExceeded(%d, %d) = %v, want %v", c.c, c.s, got, c.want)
		}
	}
	// M-4 kill: the 20% line itself, with cleared at or under 10 so only the percentage clause can
	// decide (10/48 = 20.83%, over 20%; 10/50 = 20.00%, not over, already in the table above)
	if !massClearExceeded(10, 48) {
		t.Error("massClearExceeded(10, 48) = false, want true (10 of 48 is over 20%)")
	}
}

// T-409
func TestAsciiJSON(t *testing.T) {
	in := map[string]string{"a": "\u0007\u001b\u00e9\u202e\U0001F600<b>&\"\\\u007f"}
	got, err := asciiJSON(in)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": \"\\u0007\\u001b\\u00e9\\u202e\\ud83d\\ude00<b>&\\\"\\\\\\u007f\"\n}"
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	for _, b := range got {
		if b != '\n' && (b < 0x20 || b > 0x7e) {
			t.Fatalf("byte %#x outside printable ASCII", b)
		}
	}
	var back map[string]string
	if err := json.Unmarshal(got, &back); err != nil || !reflect.DeepEqual(back, in) {
		t.Fatalf("round trip: %v %q", err, back)
	}
}

// T-410
func TestSafeText(t *testing.T) {
	in := "a\rb\nc\x1bd\u00e9" + strings.Repeat("x", 400)
	want := "a?b?c?d?" + strings.Repeat("x", 292)
	if got := safeText(in); got != want {
		t.Fatalf("got %q (%d)", got, len(got))
	}
	// M-12 kill: 0x7f (DEL) is outside the printable range 0x20-0x7e and must become "?"
	if got := safeText("a\x7fb"); got != "a?b" {
		t.Fatalf("DEL not masked: got %q", got)
	}
}

// T-411
func TestPageEntries(t *testing.T) {
	sizes := func(n int) []int {
		var in []int
		for i := 0; i < n; i++ {
			in = append(in, i)
		}
		var out []int
		next := 0
		for _, p := range pageEntries(in, propertiesPageSize) {
			for _, v := range p {
				if v != next {
					t.Fatalf("order lost at %d", v)
				}
				next++
			}
			out = append(out, len(p))
		}
		return out
	}
	cases := []struct {
		n    int
		want []int
	}{{0, nil}, {1, []int{1}}, {50, []int{50}}, {51, []int{50, 1}}, {120, []int{50, 50, 20}}}
	for _, c := range cases {
		if got := sizes(c.n); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%d entries: got %v, want %v", c.n, got, c.want)
		}
	}
}

// T-444 (transform side): the check called directly, as the read's check stops the pair first.
func TestDistinctVcsUris(t *testing.T) {
	e := func(full, uri string) syncEntry { return syncEntry{Repo: githubRepo{FullName: full}, VcsUri: uri} }
	got := distinctVcsUris([]syncEntry{e("acme/A", "github.com/acme/A"), e("acme/a", "github.com/acme/a")})
	if want := "acme/A and acme/a give the same vcsUri; nothing was sent to ReARM"; got != want {
		t.Fatalf("got %q", got)
	}
	if got := distinctVcsUris([]syncEntry{e("acme/widget", "github.com/acme/widget"), e("acme/widget2", "github.com/acme/widget2")}); got != "" {
		t.Fatalf("distinct uris refused: %q", got)
	}
}

// M-19 kill: sameOrigin folds host case (GitHub hosts are not case-sensitive in a next link), but
// still requires the same scheme and port.
func TestSameOriginHostCaseFold(t *testing.T) {
	a, _ := url.Parse("https://api.github.com/orgs/acme/properties/values")
	cases := []struct {
		b    string
		want bool
	}{
		{"https://API.GitHub.Com/orgs/acme/properties/values?page=2", true},
		{"https://api.github.com:443/orgs/acme/properties/values?page=2", true},
		{"https://api.github.com:8443/orgs/acme/properties/values?page=2", false},
		{"http://api.github.com/orgs/acme/properties/values?page=2", false},
	}
	for _, c := range cases {
		b, err := url.Parse(c.b)
		if err != nil {
			t.Fatal(err)
		}
		if got := sameOrigin(a, b); got != c.want {
			t.Errorf("sameOrigin(%q, %q) = %v, want %v", a, c.b, got, c.want)
		}
	}
}

// T-446: the client the reader builds itself (D17).
func TestNewGithubHTTPClientSettings(t *testing.T) {
	oldRoots, oldDial := githubRootCAs, githubDialContext
	t.Cleanup(func() { githubRootCAs, githubDialContext = oldRoots, oldDial })
	githubRootCAs, githubDialContext = nil, nil

	c := newGithubHTTPClient()
	if c.Timeout != 60*time.Second {
		t.Errorf("timeout %v", c.Timeout)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://api.github.com/x", nil)
	if err := c.CheckRedirect(req, []*http.Request{req}); !errors.Is(err, http.ErrUseLastResponse) || err != http.ErrUseLastResponse {
		t.Errorf("CheckRedirect = %v", err)
	}
	tr := c.Transport.(*http.Transport)
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.InsecureSkipVerify || tr.TLSClientConfig.RootCAs != nil {
		t.Errorf("TLS config %+v", tr.TLSClientConfig)
	}
	def := http.DefaultTransport.(*http.Transport).Clone()
	if reflect.ValueOf(tr.DialContext).Pointer() != reflect.ValueOf(def.DialContext).Pointer() {
		t.Error("the dial is not the default dialer's")
	}
	if tr.Proxy == nil {
		t.Error("the proxy from the environment is dropped")
	}

	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	githubRootCAs = []*x509.Certificate{srv.Certificate()}
	dialed := false
	githubDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = true
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	c = newGithubHTTPClient()
	tr = c.Transport.(*http.Transport)
	want, err := x509.SystemCertPool()
	if err != nil {
		want = x509.NewCertPool()
	}
	want.AddCert(srv.Certificate())
	if tr.TLSClientConfig.InsecureSkipVerify || tr.TLSClientConfig.RootCAs == nil || !tr.TLSClientConfig.RootCAs.Equal(want) {
		t.Error("the pool is not the system roots plus the test certificate")
	}
	if resp, err := c.Get(srv.URL); err != nil {
		t.Errorf("the test certificate is not trusted: %v", err)
	} else {
		resp.Body.Close()
	}
	if !dialed {
		t.Error("githubDialContext is not the transport's dial")
	}

	// one-field cell: the test server's own client follows redirects, so it fails the CheckRedirect assert
	tc := srv.Client()
	if tc.CheckRedirect != nil && tc.CheckRedirect(req, []*http.Request{req}) == http.ErrUseLastResponse {
		t.Error("the test client passes the redirect assert")
	}
}
