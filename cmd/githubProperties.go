/*
The MIT License (MIT)

Copyright (c) 2020 - 2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

*/

package cmd

// The GitHub side of `rearm syncgithubproperties` (task CPROP-17, design CPROP-4 round 5, sections 3.4
// and 3.5): the reader of GET /orgs/{org}/properties/values, the HTTP client it always builds itself
// (D17), and the pure transforms (vcsUri, entries, pages, the guard, the ASCII output helpers).

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	rearm "github.com/relizaio/rearm-client-go"
)

const (
	githubDefaultURL      = "https://github.com"
	githubDefaultAPIURL   = "https://api.github.com"
	githubPerPage         = 100
	githubMaxPages        = 1000
	githubMaxBodyBytes    = 16 << 20
	githubRequestTimeout  = 60 * time.Second
	githubAPIVersion      = "2022-11-28"
	githubUserAgent       = "ReARM CLI"
	propertiesPageSize    = 50 // CPROP-2 MAX_REPOSITORIES_PER_CALL
	safeTextMaxCharacters = 300
)

// The only test seams of the GitHub client (D17): both stay nil in production and are assigned only
// from _test.go code; no flag, environment variable or config key sets them, and no caller can pass a
// client. githubRootCAs is a list of certificates rather than a pool because a pool cannot be merged
// into the system pool; each is added to the system roots.
var (
	githubRootCAs     []*x509.Certificate
	githubDialContext func(ctx context.Context, network, addr string) (net.Conn, error)
)

// newGithubHTTPClient builds the one client the reader uses (D17): no redirect followed, a 60 s
// timeout, a clone of the default transport with Go's TLS verification.
func newGithubHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	if len(githubRootCAs) > 0 {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		for _, c := range githubRootCAs {
			pool.AddCert(c)
		}
		tr.TLSClientConfig.RootCAs = pool
	}
	if githubDialContext != nil {
		tr.DialContext = githubDialContext
	}
	return &http.Client{
		Transport: tr,
		Timeout:   githubRequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// githubReadCause is the kind of a failed GitHub read (3.6).
type githubReadCause string

const (
	githubCauseTokenNotValid   githubReadCause = "token not valid"
	githubCauseNoAccess        githubReadCause = "no access"
	githubCauseRateLimited     githubReadCause = "rate limited"
	githubCauseRedirect        githubReadCause = "redirect"
	githubCauseStatus          githubReadCause = "status"
	githubCauseNextLinkOffAPI  githubReadCause = "next-page link off the API"
	githubCauseTooManyPages    githubReadCause = "too many pages"
	githubCauseNotExpectedList githubReadCause = "not the expected list"
	githubCauseChanged         githubReadCause = "the organization changed during the read"
	githubCauseTransport       githubReadCause = "transport"
)

// githubReadError is a failed read: the page it failed on and the cause text of 3.6, already safe.
type githubReadError struct {
	Page  int
	Cause githubReadCause
	Text  string
}

func (e *githubReadError) Error() string { return e.Text }

// githubValueKind tells a property value's JSON form apart.
type githubValueKind string

const (
	githubValueNull   githubValueKind = "null"
	githubValueString githubValueKind = "string"
	githubValueArray  githubValueKind = "array"
)

type githubProperty struct {
	Name   string
	Kind   githubValueKind
	String string
	Array  []string
}

type githubRepo struct {
	ID         int64
	FullName   string
	Properties []githubProperty
}

var (
	githubOrgRe      = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	githubRepoNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

func validGithubOrg(org string) bool { return githubOrgRe.MatchString(org) }

// parseGithubURL checks --github-url (3.3): an absolute http or https URL with no user, query or
// fragment and an empty or "/" path.
func parseGithubURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") {
		return nil, false
	}
	return u, true
}

// parseGithubAPIURL checks --github-api-url: an absolute https URL with no user, query or fragment;
// any path is kept, a trailing "/" removed.
func parseGithubAPIURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/"), true
}

// githubHost is the host of --github-url as a vcsUri starts: lower case, the scheme's default port
// dropped, any other port kept.
func githubHost(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return host
	}
	return host + ":" + port
}

// deriveGithubAPIURL is the default of --github-api-url: api.github.com for github.com, otherwise
// <github-url>/api/v3 over https.
func deriveGithubAPIURL(u *url.URL) string {
	host := githubHost(u)
	if host == "github.com" {
		return githubDefaultAPIURL
	}
	return "https://" + host + "/api/v3"
}

// vcsUriFor is the vcsUri sent for a repository (D8, 3.5); githubURL is already checked.
func vcsUriFor(githubURL, fullName string) string {
	u, ok := parseGithubURL(githubURL)
	if !ok {
		return ""
	}
	return githubHost(u) + "/" + fullName
}

// buildEntries turns one repository's properties into batch entries (3.5): kept keys in read order,
// a string one entry, an array one per element, a null or an empty array none. Never nil.
func buildEntries(repo githubRepo, globs []string) []*rearm.RepositoryPropertyInput {
	out := []*rearm.RepositoryPropertyInput{}
	for _, p := range repo.Properties {
		if !keyKept(p.Name, globs) {
			continue
		}
		switch p.Kind {
		case githubValueString:
			out = append(out, &rearm.RepositoryPropertyInput{Key: p.Name, Value: p.String})
		case githubValueArray:
			for _, v := range p.Array {
				out = append(out, &rearm.RepositoryPropertyInput{Key: p.Name, Value: v})
			}
		}
	}
	return out
}

func keyKept(name string, globs []string) bool {
	if len(globs) == 0 {
		return true
	}
	for _, g := range globs {
		if ok, _ := path.Match(g, name); ok {
			return true
		}
	}
	return false
}

// globsMatchingNothing are the --include-key globs that match no property name of the read (D12).
func globsMatchingNothing(repos []githubRepo, globs []string) []string {
	var none []string
	for _, g := range globs {
		found := false
		for _, r := range repos {
			for _, p := range r.Properties {
				if ok, _ := path.Match(g, p.Name); ok {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			none = append(none, g)
		}
	}
	return none
}

// massClearExceeded is the guard of D11 on the run's total, in integers.
func massClearExceeded(cleared, sets int) bool {
	return cleared > 10 || cleared*100 > sets*20
}

// pageEntries cuts the entries into pages of size, order kept.
func pageEntries[T any](entries []T, size int) [][]T {
	var pages [][]T
	for start := 0; start < len(entries); start += size {
		end := start + size
		if end > len(entries) {
			end = len(entries)
		}
		pages = append(pages, entries[start:end])
	}
	return pages
}

// asciiJSON encodes v as JSON in which every rune outside U+0020 to U+007E is escaped as \uXXXX (D15).
func asciiJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	var out bytes.Buffer
	for _, r := range string(raw) {
		switch {
		case r == '\n' || (r >= 0x20 && r <= 0x7e):
			// a newline appears only between tokens (the encoder escapes one inside a string)
			out.WriteRune(r)
		case r > 0xffff:
			a, b := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, a, b)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.Bytes(), nil
}

// safeText makes a text from outside printable on one line: runes outside U+0020 to U+007E become
// "?", and it is cut to 300 characters (D15).
func safeText(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == safeTextMaxCharacters {
			break
		}
		if r < 0x20 || r > 0x7e {
			r = '?'
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// syncEntry is one repository of the read with what is sent for it.
type syncEntry struct {
	Repo       githubRepo
	VcsUri     string
	Properties []*rearm.RepositoryPropertyInput
}

// distinctVcsUris refuses two entries whose vcsUri values are equal ignoring ASCII case (D20); the
// answer is the 3.6 line without its prefix, "" when every vcsUri is distinct.
func distinctVcsUris(entries []syncEntry) string {
	seen := map[string]string{}
	for _, e := range entries {
		k := strings.ToLower(e.VcsUri)
		if other, ok := seen[k]; ok {
			a, b := other, e.Repo.FullName
			if b < a {
				a, b = b, a
			}
			return fmt.Sprintf("%s and %s give the same vcsUri; nothing was sent to ReARM", safeText(a), safeText(b))
		}
		seen[k] = e.Repo.FullName
	}
	return ""
}

// ---------------------------------------------------------------------------------------------
// The reader (3.4)

// githubReader reads one organization's property values through the client it builds itself.
type githubReader struct {
	apiURL string // checked, no trailing slash
	org    string
	token  string
	now    time.Time // observedAt, for a Retry-After time
	debug  io.Writer // nil unless --debug true
}

func (g githubReader) fail(page int, cause githubReadCause, text string) *githubReadError {
	return &githubReadError{Page: page, Cause: cause, Text: text}
}

// read gets every page, validates it, and answers the repositories sorted by lower-cased full name
// then id. Any failure answers a *githubReadError and no repository.
func (g githubReader) read(ctx context.Context) ([]githubRepo, *githubReadError) {
	client := newGithubHTTPClient()
	api, err := url.Parse(g.apiURL)
	if err != nil {
		return nil, g.fail(1, githubCauseTransport, safeText(err.Error()))
	}
	next := g.apiURL + "/orgs/" + g.org + "/properties/values?per_page=" + strconv.Itoa(githubPerPage)
	byID := map[int64]githubRepo{}
	byName := map[string]int64{}
	var repos []githubRepo
	for page := 1; next != ""; page++ {
		if page > githubMaxPages {
			return nil, g.fail(page, githubCauseTooManyPages, string(githubCauseTooManyPages))
		}
		elements, link, rerr := g.fetch(ctx, client, page, next)
		if rerr != nil {
			return nil, rerr
		}
		for i, raw := range elements {
			repo, what := g.parseElement(raw)
			if what != "" {
				return nil, g.fail(page, githubCauseNotExpectedList,
					fmt.Sprintf("%s (element %d: %s)", githubCauseNotExpectedList, i, what))
			}
			if prev, ok := byID[repo.ID]; ok {
				if !reflect.DeepEqual(prev, repo) {
					return nil, g.fail(page, githubCauseChanged, string(githubCauseChanged)+"; run again")
				}
				continue
			}
			folded := strings.ToLower(repo.FullName)
			if id, ok := byName[folded]; ok && id != repo.ID {
				return nil, g.fail(page, githubCauseChanged, string(githubCauseChanged)+"; run again")
			}
			byID[repo.ID] = repo
			byName[folded] = repo.ID
			repos = append(repos, repo)
		}
		current := next
		next = ""
		if link != "" {
			cur, _ := url.Parse(current)
			u, err := url.Parse(link)
			if err != nil {
				return nil, g.fail(page+1, githubCauseNextLinkOffAPI, string(githubCauseNextLinkOffAPI))
			}
			u = cur.ResolveReference(u)
			if !sameOrigin(api, u) {
				return nil, g.fail(page+1, githubCauseNextLinkOffAPI, string(githubCauseNextLinkOffAPI))
			}
			next = u.String()
		}
	}
	sort.SliceStable(repos, func(i, j int) bool {
		a, b := strings.ToLower(repos[i].FullName), strings.ToLower(repos[j].FullName)
		if a != b {
			return a < b
		}
		return repos[i].ID < repos[j].ID
	})
	if repos == nil {
		repos = []githubRepo{}
	}
	return repos, nil
}

// sameOrigin compares scheme, host and port, the scheme's default port filled in.
func sameOrigin(a, b *url.URL) bool {
	if !b.IsAbs() || strings.ToLower(a.Scheme) != strings.ToLower(b.Scheme) || b.User != nil {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if strings.ToLower(u.Scheme) == "http" {
			return "80"
		}
		return "443"
	}
	return strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// fetch gets one page: its elements and the next link, or the failure of 3.4.
func (g githubReader) fetch(ctx context.Context, client *http.Client, page int, pageURL string) ([]json.RawMessage, string, *githubReadError) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, "", g.fail(page, githubCauseTransport, safeText(err.Error()))
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	req.Header.Set("User-Agent", githubUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		if g.debug != nil {
			fmt.Fprintf(g.debug, "%sGET %s: %s\n", syncPrefix, safeText(pageURL), "no answer")
		}
		return nil, "", g.fail(page, githubCauseTransport, safeText(err.Error()))
	}
	defer resp.Body.Close()
	if g.debug != nil {
		fmt.Fprintf(g.debug, "%sGET %s: %d\n", syncPrefix, safeText(pageURL), resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, githubMaxBodyBytes+1))
	if err != nil {
		return nil, "", g.fail(page, githubCauseTransport, safeText(err.Error()))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", g.statusFailure(page, resp, body)
	}
	if len(body) > githubMaxBodyBytes {
		return nil, "", g.fail(page, githubCauseNotExpectedList, string(githubCauseNotExpectedList)+" (the body is over 16 MiB)")
	}
	if !json.Valid(body) {
		return nil, "", g.fail(page, githubCauseNotExpectedList, string(githubCauseNotExpectedList)+" (the body is not JSON)")
	}
	var elements []json.RawMessage
	if err := json.Unmarshal(body, &elements); err != nil || elements == nil {
		return nil, "", g.fail(page, githubCauseNotExpectedList, string(githubCauseNotExpectedList)+" (the body is not an array)")
	}
	return elements, nextLink(resp.Header.Values("Link")), nil
}

// statusFailure is the cause of a non-200 answer (3.4), with GitHub's message appended when sent.
func (g githubReader) statusFailure(page int, resp *http.Response, body []byte) *githubReadError {
	status := resp.StatusCode
	var cause githubReadCause
	var text string
	retryAfter := strings.TrimSpace(resp.Header.Get("Retry-After"))
	switch {
	case status >= 300 && status < 400:
		cause, text = githubCauseRedirect, fmt.Sprintf("redirect (%d): is the organization renamed?", status)
	case status == http.StatusUnauthorized:
		cause, text = githubCauseTokenNotValid, "token not valid (401)"
	case (status == http.StatusForbidden || status == http.StatusTooManyRequests) &&
		(strings.TrimSpace(resp.Header.Get("x-ratelimit-remaining")) == "0" || retryAfter != ""):
		cause, text = githubCauseRateLimited, "rate limited until "+g.rateLimitedUntil(resp.Header.Get("x-ratelimit-reset"), retryAfter)
	case status == http.StatusForbidden || status == http.StatusNotFound:
		cause, text = githubCauseNoAccess, fmt.Sprintf("no access (%d): the token needs Custom properties: read on the organization, or the organization does not exist", status)
	default:
		cause, text = githubCauseStatus, fmt.Sprintf("status %d", status)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) == nil {
		var msg string
		if raw, ok := obj["message"]; ok && json.Unmarshal(raw, &msg) == nil && msg != "" {
			text += ": " + safeText(msg)
		}
	}
	return g.fail(page, cause, text)
}

// rateLimitedUntil is the UTC time a rate limit ends: x-ratelimit-reset (epoch seconds), else
// observedAt plus the Retry-After seconds, else "an unknown time".
func (g githubReader) rateLimitedUntil(reset, retryAfter string) string {
	if s, err := strconv.ParseInt(strings.TrimSpace(reset), 10, 64); err == nil && s > 0 {
		return time.Unix(s, 0).UTC().Format(time.RFC3339)
	}
	if s, err := strconv.ParseInt(retryAfter, 10, 64); err == nil && s >= 0 {
		return g.now.UTC().Truncate(time.Second).Add(time.Duration(s) * time.Second).Format(time.RFC3339)
	}
	return "an unknown time"
}

var linkPartRe = regexp.MustCompile(`^\s*<([^>]*)>\s*;(.*)$`)
var relNextRe = regexp.MustCompile(`(?i)(^|;)\s*rel\s*=\s*"?([^";]*\s)?next(\s[^";]*)?"?\s*(;|$)`)

// nextLink is the URL of the rel="next" part of the Link headers, "" when there is none.
func nextLink(headers []string) string {
	for _, h := range headers {
		for _, part := range strings.Split(h, ",") {
			m := linkPartRe.FindStringSubmatch(part)
			if m != nil && relNextRe.MatchString(m[2]) {
				return m[1]
			}
		}
	}
	return ""
}

// parseElement validates one element of a page (3.4); what is "" when it is valid, otherwise what is
// wrong, never naming a value.
func (g githubReader) parseElement(raw json.RawMessage) (githubRepo, string) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return githubRepo{}, "not an object"
	}
	var repo githubRepo
	// a JSON integer: digits only, so a string, a fraction or an exponent is refused
	idRaw := bytes.TrimSpace(obj["repository_id"])
	if len(idRaw) == 0 || strings.Trim(string(idRaw), "0123456789") != "" {
		return githubRepo{}, "repository_id is not a positive integer"
	}
	id, err := strconv.ParseInt(string(idRaw), 10, 64)
	if err != nil || id <= 0 {
		return githubRepo{}, "repository_id is not a positive integer"
	}
	repo.ID = id
	var fullName string
	if fr, ok := obj["repository_full_name"]; !ok || json.Unmarshal(fr, &fullName) != nil {
		return githubRepo{}, "repository_full_name is not a string"
	}
	owner, name, found := strings.Cut(fullName, "/")
	if !found || !strings.EqualFold(owner, g.org) {
		return githubRepo{}, "repository_full_name is not a repository of the organization"
	}
	if !githubRepoNameRe.MatchString(name) || name == "." || name == ".." || strings.HasSuffix(strings.ToLower(name), ".git") {
		return githubRepo{}, "repository_full_name has a name GitHub does not give"
	}
	repo.FullName = fullName
	propsRaw, ok := obj["properties"]
	var props []json.RawMessage
	if !ok || json.Unmarshal(propsRaw, &props) != nil || props == nil {
		return githubRepo{}, "properties is not an array"
	}
	repo.Properties = []githubProperty{}
	for j, pr := range props {
		var pobj map[string]json.RawMessage
		if json.Unmarshal(pr, &pobj) != nil || pobj == nil {
			return githubRepo{}, fmt.Sprintf("properties[%d] is not an object", j)
		}
		var p githubProperty
		if nr, ok := pobj["property_name"]; !ok || json.Unmarshal(nr, &p.Name) != nil || p.Name == "" {
			return githubRepo{}, fmt.Sprintf("properties[%d].property_name is not a non-empty string", j)
		}
		vr, ok := pobj["value"]
		trimmed := bytes.TrimSpace(vr)
		switch {
		case !ok || bytes.Equal(trimmed, []byte("null")):
			// an absent value is read as null: no entry
			p.Kind = githubValueNull
		case len(trimmed) > 0 && trimmed[0] == '"':
			p.Kind = githubValueString
			if json.Unmarshal(trimmed, &p.String) != nil {
				return githubRepo{}, fmt.Sprintf("properties[%d].value is not a string, null or an array of strings", j)
			}
		case len(trimmed) > 0 && trimmed[0] == '[':
			p.Kind = githubValueArray
			var items []json.RawMessage
			if json.Unmarshal(trimmed, &items) != nil {
				return githubRepo{}, fmt.Sprintf("properties[%d].value is not a string, null or an array of strings", j)
			}
			p.Array = []string{}
			for _, it := range items {
				it = bytes.TrimSpace(it)
				var s string
				if len(it) == 0 || it[0] != '"' || json.Unmarshal(it, &s) != nil {
					return githubRepo{}, fmt.Sprintf("properties[%d].value is not a string, null or an array of strings", j)
				}
				p.Array = append(p.Array, s)
			}
		default:
			return githubRepo{}, fmt.Sprintf("properties[%d].value is not a string, null or an array of strings", j)
		}
		repo.Properties = append(repo.Properties, p)
	}
	return repo, ""
}
