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

// `rearm syncgithubproperties` (task CPROP-17, design CPROP-4 round 5, sections 3.1 and 3.3 to 3.7):
// reads every repository's GitHub custom property values of one organization and replaces each
// registered repository's ORG_SYNC set through setRepositoryPropertiesBatch, with the mass-clear
// guard on the run's total, a dry run and JSON with one outcome per repository.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

const (
	syncPrefix = "syncgithubproperties: "
	// commandLineOnlyAnnotation marks a flag that bindFlags never fills from the environment or a
	// config file (D3); set only on this command's own flag objects.
	commandLineOnlyAnnotation = "rearm-cli/command-line-only"

	syncCallSpacing     = 350 * time.Millisecond
	syncRetryDefault    = 30 * time.Second
	syncRetryMax        = 120 * time.Second
	syncRetriesPerCall  = 3
	syncMaxListingCalls = 1000
	observedAtLayout    = "2006-01-02T15:04:05.000Z"

	batchStubMessage = "setRepositoryPropertiesBatch is not available yet"
)

// outcomeNotSent is the outcome of a repository whose real page was never sent (D14).
const outcomeNotSent rearm.RepositoryPropertiesOutcomeKind = "NOT_SENT"

// outcomeUnknown is the outcome of a repository whose real page was sent and failed: the server may
// or may not have written it (CPROP-59).
const outcomeUnknown rearm.RepositoryPropertiesOutcomeKind = "UNKNOWN"

// syncResult is the run's result in the JSON (3.7).
type syncResult string

const (
	syncResultOK               syncResult = "OK"
	syncResultRefusedEntries   syncResult = "REFUSED_ENTRIES"
	syncResultMassClearRefused syncResult = "MASS_CLEAR_REFUSED"
	syncResultFailed           syncResult = "FAILED"
)

const syncGithubPropertiesLong = `Reads the custom property values of every repository of a GitHub organization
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

var (
	syncGithubOrg      string
	syncGithubURL      string
	syncGithubAPIURL   string
	syncIncludeKeys    []string
	syncDryRun         bool
	syncAllowMassClear bool

	// whether --apikey (or -k) was on the command line, recorded before bindFlags can set it (CPROP-50)
	syncAPIKeyOnCommandLine bool
)

// The clock and the sleeper of a run; the child-process tests replace them.
var (
	syncGithubNow   = time.Now
	syncGithubSleep = time.Sleep
)

var syncGithubPropertiesCmd = &cobra.Command{
	Use:   "syncgithubproperties",
	Short: "Replace the ORG_SYNC property sets of an organization's repositories with their GitHub custom properties",
	Long:  syncGithubPropertiesLong,
	// Replaces the root's hook (cobra runs only the nearest): --apikey is read as the command line
	// gave it, before initConfig's bindFlags marks it set from the environment (D14).
	PersistentPreRun: preRunRecordingAPIKey(&syncAPIKeyOnCommandLine),
	Run: func(cmd *cobra.Command, args []string) {
		o := syncOpts{
			Args:            args,
			GithubOrg:       syncGithubOrg,
			GithubURL:       syncGithubURL,
			GithubAPIURL:    syncGithubAPIURL,
			GithubAPIURLSet: cmd.Flags().Changed("github-api-url"),
			IncludeKeys:     syncIncludeKeys,
			DryRun:          syncDryRun,
			AllowMassClear:  syncAllowMassClear,
			Token:           os.Getenv("GITHUB_TOKEN"),
			AuthMode:        resolvedAuthMode,
			Debug:           debug == "true",

			APIKeyOnCommandLine: syncAPIKeyOnCommandLine,
		}
		d := syncDeps{
			Send:   sendPropertiesBatch,
			Now:    syncGithubNow,
			Sleep:  syncGithubSleep,
			Stdout: os.Stdout,
			Stderr: os.Stderr,
		}
		os.Exit(runSyncGithubProperties(context.Background(), o, d))
	},
}

func init() {
	f := syncGithubPropertiesCmd.Flags()
	f.StringVar(&syncGithubOrg, "github-org", "", "GitHub organization whose repositories' custom properties are read (required)")
	f.StringVar(&syncGithubURL, "github-url", githubDefaultURL, "GitHub web URL the vcsUris are built from; never contacted")
	f.StringVar(&syncGithubAPIURL, "github-api-url", "", "GitHub API URL, https (default https://api.github.com for github.com, otherwise <github-url>/api/v3)")
	f.StringArrayVar(&syncIncludeKeys, "include-key", nil, "Send only the properties whose name matches this glob (repeatable; default every property)")
	f.BoolVar(&syncDryRun, "dry-run", false, "Write nothing; print what would change")
	f.BoolVar(&syncAllowMassClear, "allow-mass-clear", false, "Send even when the run would clear more than 10 sets or 20% of them, or an --include-key matches no property")
	for _, name := range []string{"github-org", "github-url", "github-api-url", "include-key", "dry-run", "allow-mass-clear"} {
		_ = f.SetAnnotation(name, commandLineOnlyAnnotation, []string{"true"})
	}
	// every local refusal exits 2, a flag parse error included (3.3)
	syncGithubPropertiesCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return localRefusalError{err}
	})
	rootCmd.AddCommand(syncGithubPropertiesCmd)
}

// localRefusalError is a flag error of a command whose local refusals exit 2: cobra prints it and the
// usage as for any flag error, and Execute exits 2 instead of 1.
type localRefusalError struct{ err error }

func (e localRefusalError) Error() string { return e.err.Error() }
func (e localRefusalError) Unwrap() error { return e.err }

// syncOpts is what the command line and the environment gave the run.
type syncOpts struct {
	Args            []string
	GithubOrg       string
	GithubURL       string
	GithubAPIURL    string
	GithubAPIURLSet bool
	IncludeKeys     []string
	DryRun          bool
	AllowMassClear  bool
	Token           string
	AuthMode        func() string
	Debug           bool

	APIKeyOnCommandLine bool
}

type batchResult = rearm.SetRepositoryPropertiesBatchSetRepositoryPropertiesBatchSetRepositoryPropertiesBatchResult
type batchOutcome = rearm.SetRepositoryPropertiesBatchSetRepositoryPropertiesBatchSetRepositoryPropertiesBatchResultOutcomesRepositoryPropertiesOutcome

// syncDeps are the run's outside world, so every step is testable in process.
type syncDeps struct {
	Send   func(ctx context.Context, in *rearm.SetRepositoryPropertiesBatchInput) (*batchResult, error)
	Now    func() time.Time
	Sleep  func(time.Duration)
	Stdout io.Writer
	Stderr io.Writer
}

// sendPropertiesBatch sends one call through rearm.Raw, so a 429's StatusError (with RetryAfter)
// reaches the run; the typed function would wrap it.
func sendPropertiesBatch(ctx context.Context, in *rearm.SetRepositoryPropertiesBatchInput) (*batchResult, error) {
	raw, err := rearm.Raw(ctx, rearmClient(), "SetRepositoryPropertiesBatch", rearm.SetRepositoryPropertiesBatch_Operation,
		map[string]any{"batch": in})
	if err != nil {
		return nil, err
	}
	var resp rearm.SetRepositoryPropertiesBatchResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("the answer is not the batch result: %v", err)
	}
	if resp.SetRepositoryPropertiesBatch == nil {
		return nil, errors.New("the answer holds no setRepositoryPropertiesBatch")
	}
	return resp.SetRepositoryPropertiesBatch, nil
}

// The JSON document of 3.7; field order as written.
type syncJSON struct {
	GithubOrg            string         `json:"githubOrg"`
	DryRun               bool           `json:"dryRun"`
	ObservedAt           string         `json:"observedAt"`
	IncludeKeys          []string       `json:"includeKeys"`
	AllowMassClear       bool           `json:"allowMassClear"`
	Result               syncResult     `json:"result"`
	Error                *string        `json:"error"`
	Counts               syncCounts     `json:"counts"`
	ClearedSets          int            `json:"clearedSets"`
	ClearedSetsUnknown   int            `json:"clearedSetsUnknown"`
	OrganizationSets     int            `json:"organizationSets"`
	GithubOrgSets        int            `json:"githubOrgSets"`
	MassClearExceeded    bool           `json:"massClearExceeded"`
	Repositories         []syncRepoJSON `json:"repositories"`
	UnlistedVcsUris      []string       `json:"unlistedVcsUris"`
	OtherUnlistedVcsUris []string       `json:"otherUnlistedVcsUris"`
}

type syncCounts struct {
	Read                 int `json:"read"`
	Changed              int `json:"changed"`
	Unchanged            int `json:"unchanged"`
	SkippedNotRegistered int `json:"skippedNotRegistered"`
	Refused              int `json:"refused"`
	Unknown              int `json:"unknown"`
	NotSent              int `json:"notSent"`
}

type syncPropJSON struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type syncRepoJSON struct {
	GithubRepository string                                `json:"githubRepository"`
	RepositoryID     int64                                 `json:"repositoryId"`
	VcsUri           string                                `json:"vcsUri"`
	Properties       []syncPropJSON                        `json:"properties"`
	Outcome          rearm.RepositoryPropertiesOutcomeKind `json:"outcome"`
	Reason           *string                               `json:"reason"`
	RepositoryUri    *string                               `json:"repositoryUri"`
}

// syncRun is one run's state.
type syncRun struct {
	o          syncOpts
	d          syncDeps
	observedAt string
	calls      int // ReARM calls made, for the spacing
}

func (r *syncRun) line(format string, a ...any) {
	fmt.Fprintf(r.d.Stderr, syncPrefix+format+"\n", a...)
}

// runSyncGithubProperties runs the steps of 3.3 and answers the exit code (D16).
func runSyncGithubProperties(ctx context.Context, o syncOpts, d syncDeps) int {
	r := &syncRun{o: o, d: d}
	return r.run(ctx)
}

// localChecks is step 1: each refusal exits 2 with nothing on stdout. It answers the checked API URL.
func (r *syncRun) localChecks() (string, bool) {
	o := r.o
	if len(o.Args) > 0 {
		r.line("takes no arguments")
		return "", false
	}
	if o.APIKeyOnCommandLine {
		r.line("%s", apiKeyOnCommandLineRefusal)
		return "", false
	}
	if o.GithubOrg == "" {
		r.line("--github-org is required")
		return "", false
	}
	if !validGithubOrg(o.GithubOrg) {
		r.line("--github-org must be a GitHub organization name: letters, digits and hyphens, at most 39 characters, not starting with a hyphen")
		return "", false
	}
	gu, ok := parseGithubURL(o.GithubURL)
	if !ok {
		r.line("--github-url must be an http or https URL with no path, query or credentials")
		return "", false
	}
	apiURL := deriveGithubAPIURL(gu)
	if o.GithubAPIURLSet {
		if apiURL, ok = parseGithubAPIURL(o.GithubAPIURL); !ok {
			r.line("--github-api-url must be an https URL with no query or credentials")
			return "", false
		}
	}
	for _, g := range o.IncludeKeys {
		if _, err := path.Match(g, ""); err != nil {
			r.line("--include-key %s is not a valid pattern", strconv.QuoteToASCII(g))
			return "", false
		}
	}
	token := strings.Trim(o.Token, " \t\r\n")
	if token == "" {
		r.line("set the GitHub token in the environment variable GITHUB_TOKEN; it needs the organization permission Custom properties: read")
		return "", false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < 0x21 || token[i] > 0x7e {
			r.line("GITHUB_TOKEN holds characters no token has (only printable ASCII without spaces)")
			return "", false
		}
	}
	r.o.Token = token
	if o.AuthMode != nil && o.AuthMode() == authGitHubOIDC {
		r.line("a GitHub Actions identity cannot write organization-wide properties (ReARM refuses federated callers); use an ORGANIZATION_RW key, or a FREEFORM or USER key with organization write")
		return "", false
	}
	return apiURL, true
}

func (r *syncRun) run(ctx context.Context) int {
	apiURL, ok := r.localChecks()
	if !ok {
		return 2
	}
	o := r.o
	// D5: read once, before the first GitHub request
	now := r.d.Now().UTC()
	r.observedAt = now.Format(observedAtLayout)

	reader := githubReader{apiURL: apiURL, org: o.GithubOrg, token: o.Token, now: now}
	if o.Debug {
		reader.debug = r.d.Stderr
	}
	repos, rerr := reader.read(ctx)
	if rerr != nil {
		r.line("reading the property values of %s from GitHub failed on page %d: %s; nothing was sent to ReARM", o.GithubOrg, rerr.Page, rerr.Text)
		return 1
	}

	entries := make([]syncEntry, 0, len(repos))
	for _, repo := range repos {
		entries = append(entries, syncEntry{Repo: repo, VcsUri: vcsUriFor(o.GithubURL, repo.FullName), Properties: buildEntries(repo, o.IncludeKeys)})
	}
	if msg := distinctVcsUris(entries); msg != "" {
		r.line("%s", msg)
		return 1
	}

	if !o.AllowMassClear {
		if none := globsMatchingNothing(repos, o.IncludeKeys); len(none) > 0 {
			for _, g := range none {
				r.line("--include-key %s matches no property of the read; nothing was sent (with --allow-mass-clear it is sent anyway)", strconv.QuoteToASCII(g))
			}
			return 2
		}
	}

	// Phase 1: the dry run of every page, then the listing pass (D10, D19)
	pages := pageEntries(entries, propertiesPageSize)
	dryResults := make([]*batchResult, len(pages))
	var orgSets []int
	for i, page := range pages {
		res, err := r.call(ctx, fmt.Sprintf("page %d", i+1), r.input(page, true, false, false, nil))
		if err != nil {
			if !r.phaseOneRefusal(err) {
				r.line("the dry run of page %d of %d failed: %s; nothing was sent", i+1, len(pages), r.message(err))
			}
			return 1
		}
		dryResults[i] = res
		orgSets = append(orgSets, res.OrganizationSets)
	}
	listed, listSets, ok := r.listingPass(ctx)
	if !ok {
		return 1
	}
	orgSets = append(orgSets, listSets...)

	// the checks after the last call (3.3 step 6)
	for _, s := range orgSets[1:] {
		if s != orgSets[0] {
			r.line("the organization's ORG_SYNC sets changed during the dry run (%d, then %d); run again; nothing was sent", orgSets[0], s)
			return 1
		}
	}
	for i, page := range pages {
		if !outcomesMatch(page, dryResults[i]) {
			r.line("the dry run of page %d answered outcomes that do not match the entries sent; nothing was sent", i+1)
			return 1
		}
	}
	resolved := map[string]string{}
	cleared := 0
	var wouldClear []string
	for i, page := range pages {
		cleared += dryResults[i].ClearedSets
		for j, oc := range dryResults[i].Outcomes {
			name := page[j].Repo.FullName
			if oc.Outcome == rearm.RepositoryPropertiesOutcomeKindChanged && len(page[j].Properties) == 0 {
				wouldClear = append(wouldClear, name)
			}
			if oc.RepositoryUri == nil {
				continue
			}
			if other, dup := resolved[*oc.RepositoryUri]; dup {
				a, b := other, name
				if b < a {
					a, b = b, a
				}
				r.line("%s and %s resolve to the same ReARM repository %s; nothing was sent", a, b, safeText(*oc.RepositoryUri))
				return 1
			}
			resolved[*oc.RepositoryUri] = name
		}
	}
	// CPROP-59: only the stored uris under this run's host and owner are this job's; the others
	// belong to another GitHub organization's job and leave the guard's base
	scope := syncScopePrefix(o.GithubURL, o.GithubOrg)
	unlisted, other := []string{}, []string{}
	for _, u := range listed {
		if _, named := resolved[u]; named {
			continue
		}
		if inSyncScope(u, scope) {
			unlisted = append(unlisted, u)
		} else {
			other = append(other, u)
		}
	}
	sets := orgSets[0]
	scopeSets := sets - len(other)
	if scopeSets < 0 {
		scopeSets = 0
	}
	exceeded := massClearExceeded(cleared, scopeSets)

	doc := syncJSON{
		GithubOrg:            o.GithubOrg,
		DryRun:               o.DryRun,
		ObservedAt:           r.observedAt,
		IncludeKeys:          append([]string{}, o.IncludeKeys...),
		AllowMassClear:       o.AllowMassClear,
		ClearedSets:          cleared,
		OrganizationSets:     sets,
		GithubOrgSets:        scopeSets,
		MassClearExceeded:    exceeded,
		UnlistedVcsUris:      unlisted,
		OtherUnlistedVcsUris: other,
	}
	dryOutcomes := flattenOutcomes(dryResults)

	// the guard (D11)
	if exceeded && !o.AllowMassClear {
		guard := fmt.Sprintf("this run would clear %d of the %d ORG_SYNC sets under %s (more than 10, or more than 20%%); nothing was sent; pass --allow-mass-clear to clear them", cleared, scopeSets, safeText(scope))
		r.fillRepositories(&doc, entries, dryOutcomes, dryOutcomes, 0)
		doc.Result = syncResultMassClearRefused
		doc.Error = &guard
		r.printJSON(doc)
		r.line("%s", guard)
		sort.Strings(wouldClear)
		for _, n := range wouldClear {
			r.line("would clear %s", n)
		}
		r.summary(doc, true, len(entries) == 0)
		return 2
	}

	if o.DryRun {
		r.fillRepositories(&doc, entries, dryOutcomes, dryOutcomes, 0)
		return r.finish(doc, true, len(entries) == 0)
	}

	// Phase 2: the real pages, stopping at the first failure (D14)
	realOutcomes := make([]*batchOutcome, 0, len(entries))
	realCleared := 0
	for k, page := range pages {
		res, err := r.call(ctx, fmt.Sprintf("page %d", k+1), r.input(page, false, false, o.AllowMassClear, nil))
		var msg string
		if err != nil {
			msg = r.message(err)
		} else if !outcomesMatch(page, res) {
			msg = "the answer's outcomes do not match the entries sent"
		}
		if msg != "" {
			// the page was sent: the server may have stored it, whatever the failure (CPROP-59)
			fail := fmt.Sprintf("page %d of %d failed: %s; it may or may not have been written", k+1, len(pages), msg)
			if k > 0 {
				fail += fmt.Sprintf("; pages 1 to %d were written", k)
			}
			if k+1 < len(pages) {
				fail += fmt.Sprintf("; pages %d to %d were not sent", k+2, len(pages))
			}
			fail += "; running again is safe"
			doc.ClearedSets = realCleared
			doc.ClearedSetsUnknown = dryResults[k].ClearedSets
			r.fillRepositories(&doc, entries, realOutcomes, dryOutcomes, len(realOutcomes)+len(page))
			doc.Result = syncResultFailed
			doc.Error = &fail
			r.printJSON(doc)
			r.line("%s", fail)
			r.summary(doc, false, false)
			return 1
		}
		realCleared += res.ClearedSets
		realOutcomes = append(realOutcomes, res.Outcomes...)
	}
	doc.ClearedSets = realCleared
	r.fillRepositories(&doc, entries, realOutcomes, dryOutcomes, 0)
	return r.finish(doc, false, len(entries) == 0)
}

// finish prints the JSON and the summary of a run that answered every page, and answers its exit code.
func (r *syncRun) finish(doc syncJSON, dry, emptyRead bool) int {
	doc.Result = syncResultOK
	if doc.Counts.Refused > 0 {
		doc.Result = syncResultRefusedEntries
	}
	r.printJSON(doc)
	r.summary(doc, dry, emptyRead)
	if doc.Counts.Refused > 0 || doc.Counts.NotSent > 0 {
		return 1
	}
	return 0
}

func (r *syncRun) printJSON(doc syncJSON) {
	b, err := asciiJSON(doc)
	if err != nil {
		r.line("the output could not be encoded: %s", safeText(err.Error()))
		return
	}
	r.d.Stdout.Write(append(b, '\n'))
}

// summary prints the run's stderr summary, refused lines and the unlisted repositories (3.6).
func (r *syncRun) summary(doc syncJSON, dry, emptyRead bool) {
	if emptyRead {
		r.line("GitHub returned no repository for %s", doc.GithubOrg)
	}
	prefix := ""
	if dry {
		prefix = "dry run: "
	}
	c := doc.Counts
	notSent := ""
	if c.Unknown > 0 {
		notSent += fmt.Sprintf(", %d may or may not have been written", c.Unknown)
	}
	if doc.ClearedSetsUnknown > 0 {
		notSent += fmt.Sprintf(", %d more may or may not have been cleared", doc.ClearedSetsUnknown)
	}
	if c.NotSent > 0 {
		notSent += fmt.Sprintf(", %d not sent", c.NotSent)
	}
	r.line("%s%s: %d repositories read; %d changed, %d unchanged, %d not registered in ReARM, %d refused, %d cleared%s",
		prefix, doc.GithubOrg, c.Read, c.Changed, c.Unchanged, c.SkippedNotRegistered, c.Refused, doc.ClearedSets, notSent)
	for _, repo := range doc.Repositories {
		if repo.Outcome != rearm.RepositoryPropertiesOutcomeKindRefused {
			continue
		}
		reason := ""
		if repo.Reason != nil {
			reason = *repo.Reason
		}
		hint := ""
		if reason == "properties: more than 200 entries" || reason == "properties: more than 100 different keys" {
			hint = "; send fewer keys with --include-key"
		}
		r.line("refused %s: %s%s", repo.GithubRepository, safeText(reason), hint)
	}
	if len(doc.UnlistedVcsUris) > 0 {
		r.line("%d repositories hold an ORG_SYNC set in ReARM and were not in the read (deleted, renamed, transferred or not visible to the token); they are left as they are:", len(doc.UnlistedVcsUris))
		for _, u := range doc.UnlistedVcsUris {
			r.line("not in the read: %s", safeText(u))
		}
	}
	if len(doc.OtherUnlistedVcsUris) > 0 {
		r.line("%d more repositories hold an ORG_SYNC set in ReARM under another host or GitHub organization than %s; they are left to that organization's job and listed in otherUnlistedVcsUris", len(doc.OtherUnlistedVcsUris), safeText(syncScopePrefix(r.o.GithubURL, doc.GithubOrg)))
	}
}

// fillRepositories writes the repositories and counts: outcomes[i] for entry i, UNKNOWN past the
// end up to unknownEnd, NOT_SENT after; repositoryUri of an UNKNOWN or NOT_SENT entry is the dry run's.
func (r *syncRun) fillRepositories(doc *syncJSON, entries []syncEntry, outcomes, dry []*batchOutcome, unknownEnd int) {
	doc.Repositories = make([]syncRepoJSON, 0, len(entries))
	doc.Counts = syncCounts{Read: len(entries)}
	for i, e := range entries {
		props := make([]syncPropJSON, 0, len(e.Properties))
		for _, p := range e.Properties {
			props = append(props, syncPropJSON{Key: p.Key, Value: p.Value})
		}
		row := syncRepoJSON{GithubRepository: e.Repo.FullName, RepositoryID: e.Repo.ID, VcsUri: e.VcsUri, Properties: props}
		if i < len(outcomes) {
			row.Outcome, row.Reason, row.RepositoryUri = outcomes[i].Outcome, outcomes[i].Reason, outcomes[i].RepositoryUri
		} else {
			row.Outcome = outcomeNotSent
			if i < unknownEnd {
				row.Outcome = outcomeUnknown
			}
			if i < len(dry) {
				row.RepositoryUri = dry[i].RepositoryUri
			}
		}
		switch row.Outcome {
		case rearm.RepositoryPropertiesOutcomeKindChanged:
			doc.Counts.Changed++
		case rearm.RepositoryPropertiesOutcomeKindUnchanged:
			doc.Counts.Unchanged++
		case rearm.RepositoryPropertiesOutcomeKindSkippedNotRegistered:
			doc.Counts.SkippedNotRegistered++
		case rearm.RepositoryPropertiesOutcomeKindRefused:
			doc.Counts.Refused++
		case outcomeUnknown:
			doc.Counts.Unknown++
		case outcomeNotSent:
			doc.Counts.NotSent++
		}
		doc.Repositories = append(doc.Repositories, row)
	}
}

func flattenOutcomes(results []*batchResult) []*batchOutcome {
	var out []*batchOutcome
	for _, res := range results {
		out = append(out, res.Outcomes...)
	}
	return out
}

// outcomesMatch: one outcome per entry, in order, each naming the entry's vcsUri.
func outcomesMatch(page []syncEntry, res *batchResult) bool {
	if res == nil || len(res.Outcomes) != len(page) {
		return false
	}
	for i, oc := range res.Outcomes {
		if oc == nil || oc.VcsUri != page[i].VcsUri {
			return false
		}
	}
	return true
}

// input builds one call; every list is non-nil, so it goes out as [] and never as null.
func (r *syncRun) input(page []syncEntry, dryRun, complete, allowMassClear bool, unlistedAfter *string) *rearm.SetRepositoryPropertiesBatchInput {
	entries := make([]*rearm.RepositoryPropertiesEntryInput, 0, len(page))
	for _, e := range page {
		props := e.Properties
		if props == nil {
			props = []*rearm.RepositoryPropertyInput{}
		}
		entries = append(entries, &rearm.RepositoryPropertiesEntryInput{VcsUri: e.VcsUri, Properties: props})
	}
	observedAt := r.observedAt
	return &rearm.SetRepositoryPropertiesBatchInput{
		Entries:        entries,
		ObservedAt:     &observedAt,
		DryRun:         &dryRun,
		AllowMassClear: &allowMassClear,
		Complete:       &complete,
		UnlistedAfter:  unlistedAfter,
	}
}

// call sends one ReARM call at least 350 ms after the previous one, and on an HTTP 429 waits its
// Retry-After (30 s when absent, at most 120 s) and resends it, at most 3 times (D13).
func (r *syncRun) call(ctx context.Context, label string, in *rearm.SetRepositoryPropertiesBatchInput) (*batchResult, error) {
	if r.calls > 0 {
		r.d.Sleep(syncCallSpacing)
	}
	r.calls++
	for retry := 0; ; retry++ {
		res, err := r.d.Send(ctx, in)
		var se *rearm.StatusError
		if err == nil || !errors.As(err, &se) || se.StatusCode != 429 || retry == syncRetriesPerCall {
			return res, err
		}
		wait := se.RetryAfter
		if wait <= 0 {
			wait = syncRetryDefault
		}
		if wait > syncRetryMax {
			wait = syncRetryMax
		}
		r.line("ReARM rate limit on %s; waiting %d s (retry %d of %d)", label, int(wait/time.Second), retry+1, syncRetriesPerCall)
		r.d.Sleep(wait)
	}
}

// message is a ReARM error as printed: the GraphQL messages joined, or the error text, made safe.
func (r *syncRun) message(err error) string {
	return safeText(describeError(err))
}

// phaseOneRefusal prints the too-old line (on the run's first call) or the not-authorized line,
// and reports whether it printed one.
func (r *syncRun) phaseOneRefusal(err error) bool {
	if r.calls == 1 && serverTooOld(err) {
		r.line("the ReARM server does not support the org-wide property sync (setRepositoryPropertiesBatch with clearedSets); upgrade ReARM; nothing was sent")
		return true
	}
	if strings.Contains(describeError(err), "Not authorized") {
		r.line("ReARM answered Not authorized: the credential needs organization-wide write (an ORGANIZATION_RW key, or a FREEFORM or USER key with READ_WRITE or ADMIN on the organization); nothing was sent")
		return true
	}
	return false
}

// serverTooOld: a FieldUndefined error, the programmatic endpoint's refusal, or the CPROP-1 stub.
func serverTooOld(err error) bool {
	if isFieldUndefinedError(err) || strings.Contains(err.Error(), "not available on the programmatic endpoint") {
		return true
	}
	var gqlErrs rearm.GraphQLErrors
	if errors.As(err, &gqlErrs) {
		for _, e := range gqlErrs {
			if e.Message == batchStubMessage || strings.Contains(e.Message, "not available on the programmatic endpoint") {
				return true
			}
		}
	}
	return false
}

// listingPass lists the stored sets not named by the run (D19): zero-entry dry-run calls with
// complete true, paged by unlistedAfter, each answer checked for byte order and an advancing cursor.
// It answers the listed uris in the server's order and each call's organizationSets.
func (r *syncRun) listingPass(ctx context.Context) ([]string, []int, bool) {
	listed := []string{}
	var sets []int
	var cursor *string
	for n := 1; ; n++ {
		fail := func(msg string) ([]string, []int, bool) {
			r.line("listing the repositories not in the read failed on call %d: %s; nothing was sent", n, msg)
			return nil, nil, false
		}
		if n > syncMaxListingCalls {
			return fail(fmt.Sprintf("more than %d listing calls", syncMaxListingCalls))
		}
		res, err := r.call(ctx, fmt.Sprintf("listing call %d", n), r.input(nil, true, true, false, cursor))
		if err != nil {
			if r.phaseOneRefusal(err) {
				return nil, nil, false
			}
			return fail(r.message(err))
		}
		uris := res.UnlistedVcsUris
		for i := 1; i < len(uris); i++ {
			if uris[i] <= uris[i-1] {
				return fail("the answer is not in byte order")
			}
		}
		if (cursor != nil && len(uris) > 0 && uris[0] <= *cursor) || (res.UnlistedMore && len(uris) == 0) {
			return fail("the cursor did not advance")
		}
		listed = append(listed, uris...)
		sets = append(sets, res.OrganizationSets)
		if !res.UnlistedMore {
			return listed, sets, true
		}
		last := uris[len(uris)-1]
		cursor = &last
	}
}

// syncScopePrefix is "<host>/<org>/" in lower case: the stored uris this run's job owns (CPROP-59).
func syncScopePrefix(githubURL, org string) string {
	return strings.ToLower(vcsUriFor(githubURL, org) + "/")
}

// inSyncScope: the stored uri, in lower case and without an http or https scheme, starts with the
// scope prefix. These are the forms ReARM matches a sent uri to (exact, https://, http://, case
// folded); any other stored form is out of scope.
func inSyncScope(storedUri, prefix string) bool {
	u := strings.ToLower(storedUri)
	if strings.HasPrefix(u, "https://") {
		u = u[len("https://"):]
	} else if strings.HasPrefix(u, "http://") {
		u = u[len("http://"):]
	}
	return strings.HasPrefix(u, prefix)
}
