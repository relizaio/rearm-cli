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

// `rearm setproperties` (task CPROP-21, design CPROP-10 round 4, sections 3.1 and 3.3 to 3.6): replaces
// the CI property set of one VCS repository through setPropertiesProgrammatic, from --property flags or
// a file in one of GitHub's two shapes. ReARM decides the source; the command cannot send one.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

const setPropsPrefix = "setproperties: "

// setPropsResult is the run's result in the JSON (3.6).
type setPropsResult string

const (
	setPropsResultOK     setPropsResult = "OK"
	setPropsResultFailed setPropsResult = "FAILED"
)

const setPropertiesLong = `Replaces the CI property set of one VCS repository in ReARM, from that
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

const (
	setPropsNotAuthorized = "ReARM answered Not authorized: the credential may not write this repository's properties, or the repository is not registered in its organization (ReARM does not say which); the credential needs write on every component of the repository (an ORGANIZATION_RW key, a COMPONENT key only when its component is the repository's only one, or a FREEFORM, USER or federated identity with write on each), and a repository with no component takes organization-wide write; for a uri that two repositories match, use --component; nothing was written"
	setPropsTooOld        = "the ReARM server does not support setting repository properties from CI (setPropertiesProgrammatic); upgrade ReARM; nothing was written"
	setPropsNoResult      = "the answer holds no setPropertiesProgrammatic result"
)

// The flags of this command, never the shared component, vcsUri or properties variables (3.3).
var (
	setPropsVcsUri      string
	setPropsComponent   string
	setPropsProperties  []string
	setPropsFile        string
	setPropsFormat      string
	setPropsIncludeKeys []string
	setPropsAllowEmpty  bool
	setPropsObservedAt  string

	// whether --apikey (or -k) was on the command line, recorded before bindFlags can set it (D14)
	setPropsAPIKeyOnCommandLine bool
)

// The clock and the sleeper of a run; only test code replaces them.
var (
	setPropsNow   = time.Now
	setPropsSleep = time.Sleep
)

var setPropertiesCmd = &cobra.Command{
	Use:   "setproperties",
	Short: "Replace the CI property set of one VCS repository, from its own pipeline",
	Long:  setPropertiesLong,
	// Replaces the root's hook (cobra runs only the nearest): --apikey is read as the command line
	// gave it, before initConfig's bindFlags marks it set from the environment (D14).
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		setPropsAPIKeyOnCommandLine = cmd.Flags().Changed("apikey")
		initConfig(cmd)
	},
	Run: func(cmd *cobra.Command, args []string) {
		o := setPropsOptsFrom(cmd, args)
		d := setPropsDeps{
			Send:     sendSetProperties,
			ReadFile: readPropertiesFile,
			Now:      setPropsNow,
			Sleep:    setPropsSleep,
			Getenv:   os.Getenv,
			Stdout:   os.Stdout,
			Stderr:   os.Stderr,
		}
		os.Exit(runSetProperties(context.Background(), o, d))
	},
}

func init() {
	f := setPropertiesCmd.Flags()
	f.StringVar(&setPropsVcsUri, "vcsuri", "", "URI of the VCS repository whose properties are replaced (or --component)")
	f.StringVar(&setPropsComponent, "component", "", "UUID of a component whose VCS repository is written (or --vcsuri)")
	f.StringArrayVar(&setPropsProperties, "property", nil, "A property as key=value (repeatable; the value is kept as given, commas and '=' included)")
	f.StringVar(&setPropsFile, "propertiesfile", "", "File holding the properties in the shape --propertiesformat names")
	f.StringVar(&setPropsFormat, "propertiesformat", "", "Shape of --propertiesfile: github-rest or github-event")
	f.StringArrayVar(&setPropsIncludeKeys, "include-key", nil, "Send only the properties whose name matches this glob (repeatable; default every property)")
	f.BoolVar(&setPropsAllowEmpty, "allow-empty", false, "Send an empty set, which clears the repository's set")
	f.StringVar(&setPropsObservedAt, "observedat", "", "When the properties were observed at their source, RFC 3339 (default now)")
	for _, name := range []string{"vcsuri", "component", "property", "propertiesfile", "propertiesformat", "include-key", "allow-empty", "observedat"} {
		_ = f.SetAnnotation(name, commandLineOnlyAnnotation, []string{"true"})
	}
	// every local refusal exits 2, a flag parse error included (D17)
	setPropertiesCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return localRefusalError{err}
	})
	rootCmd.AddCommand(setPropertiesCmd)
}

// setPropsOptsFrom reads the parsed flags; a flag not on the command line is nil.
func setPropsOptsFrom(cmd *cobra.Command, args []string) setPropsOpts {
	changed := func(name, value string) *string {
		if !cmd.Flags().Changed(name) {
			return nil
		}
		return &value
	}
	return setPropsOpts{
		Args:                args,
		APIKeyOnCommandLine: setPropsAPIKeyOnCommandLine,
		VcsUri:              changed("vcsuri", setPropsVcsUri),
		Component:           changed("component", setPropsComponent),
		Properties:          append([]string{}, setPropsProperties...),
		File:                changed("propertiesfile", setPropsFile),
		Format:              changed("propertiesformat", setPropsFormat),
		IncludeKeys:         append([]string{}, setPropsIncludeKeys...),
		AllowEmpty:          setPropsAllowEmpty,
		ObservedAt:          setPropsObservedAt,
		AuthMode:            resolvedAuthMode,
	}
}

// setPropsOpts is what the command line gave the run; a nil string is a flag not given.
type setPropsOpts struct {
	Args                []string
	APIKeyOnCommandLine bool
	VcsUri              *string
	Component           *string
	Properties          []string
	File                *string
	Format              *string
	IncludeKeys         []string
	AllowEmpty          bool
	ObservedAt          string
	AuthMode            func() string
}

type setPropsAnswer = rearm.SetPropertiesProgrammaticSetPropertiesProgrammaticSetPropertiesResult

// setPropsDeps are the run's outside world, so every step runs in process.
type setPropsDeps struct {
	// Send makes one call; a nil answer without an error is an answer holding no result
	Send     func(ctx context.Context, in *rearm.SetPropertiesInput) (*setPropsAnswer, error)
	ReadFile func(path string) ([]byte, error)
	Now      func() time.Time
	Sleep    func(time.Duration)
	Getenv   func(string) string
	Stdout   io.Writer
	Stderr   io.Writer
}

// sendSetProperties sends one call through rearm.Raw, so a 429's StatusError (with RetryAfter) reaches
// the run; the typed function would wrap it (D12).
func sendSetProperties(ctx context.Context, in *rearm.SetPropertiesInput) (*setPropsAnswer, error) {
	raw, err := rearm.Raw(ctx, rearmClient(), "SetPropertiesProgrammatic", rearm.SetPropertiesProgrammatic_Operation,
		map[string]any{"write": in})
	if err != nil {
		return nil, err
	}
	var resp rearm.SetPropertiesProgrammaticResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("the answer is not the setPropertiesProgrammatic result: %v", err)
	}
	return resp.SetPropertiesProgrammatic, nil
}

// The JSON document of 3.6; field order as written.
type setPropsJSON struct {
	VcsUri        *string                                `json:"vcsUri"`
	Component     *string                                `json:"component"`
	ObservedAt    string                                 `json:"observedAt"`
	IncludeKeys   []string                               `json:"includeKeys"`
	AllowEmpty    bool                                   `json:"allowEmpty"`
	Properties    []syncPropJSON                         `json:"properties"`
	Result        setPropsResult                         `json:"result"`
	Error         *string                                `json:"error"`
	Outcome       *rearm.RepositoryPropertiesOutcomeKind `json:"outcome"`
	Source        *rearm.PropertySource                  `json:"source"`
	RepositoryUri *string                                `json:"repositoryUri"`
}

type setPropsRun struct {
	o setPropsOpts
	d setPropsDeps
}

func (r *setPropsRun) line(format string, a ...any) {
	fmt.Fprintf(r.d.Stderr, setPropsPrefix+format+"\n", a...)
}

// runSetProperties runs the steps of 3.3 and answers the exit code (D17).
func runSetProperties(ctx context.Context, o setPropsOpts, d setPropsDeps) int {
	r := &setPropsRun{o: o, d: d}
	code, err := r.run(ctx)
	var refusal *setPropsRefusal
	if errors.As(err, &refusal) {
		r.line("%s", refusal.line)
	}
	return code
}

// localChecks is step 1: each refusal exits 2 with nothing on stdout and nothing sent. It answers the
// parsed --property entries and the observedAt given (or "").
func (r *setPropsRun) localChecks() ([]*rearm.RepositoryPropertyInput, string, error) {
	o := r.o
	if len(o.Args) > 0 {
		return nil, "", refusef("takes no arguments")
	}
	if o.APIKeyOnCommandLine {
		return nil, "", refusef("give the API key secret in the environment variable REARM_APIKEY (or REARM_API_KEY), not with --apikey: a command line shows in process lists and CI logs; nothing was sent")
	}
	if err := checkTarget(o.VcsUri, o.Component); err != nil {
		return nil, "", err
	}
	switch {
	case len(o.Properties) > 0 && o.File != nil:
		return nil, "", refusef("--property and --propertiesfile are mutually exclusive")
	case o.Format != nil && o.File == nil:
		return nil, "", refusef("--propertiesformat needs --propertiesfile")
	case o.File != nil && o.Format == nil:
		return nil, "", refusef("--propertiesfile needs --propertiesformat github-rest or github-event")
	case o.Format != nil && *o.Format != string(propertiesFormatGithubRest) && *o.Format != string(propertiesFormatGithubEvent):
		return nil, "", refusef("--propertiesformat must be github-rest or github-event")
	case len(o.Properties) == 0 && o.File == nil && !o.AllowEmpty:
		return nil, "", refusef("give --property or --propertiesfile, or --allow-empty alone to clear the set")
	}
	entries := make([]*rearm.RepositoryPropertyInput, 0, len(o.Properties))
	for i, s := range o.Properties {
		e, err := parsePropertyFlag(i+1, s)
		if err != nil {
			return nil, "", err
		}
		entries = append(entries, e)
	}
	for _, g := range o.IncludeKeys {
		if _, err := path.Match(g, ""); err != nil {
			return nil, "", refusef("--include-key %s is not a valid pattern", quoteName(g))
		}
	}
	observedAt := ""
	if o.ObservedAt != "" {
		var err error
		if observedAt, err = parseObservedAt(o.ObservedAt); err != nil {
			return nil, "", err
		}
	}
	if o.Format != nil && *o.Format == string(propertiesFormatGithubEvent) && o.ObservedAt == "" {
		if n, ok := runAttempt(r.d.Getenv("GITHUB_RUN_ATTEMPT")); ok && n > 1 {
			return nil, "", refusef("--propertiesformat github-event on a re-run (GITHUB_RUN_ATTEMPT %d) would write the first attempt's event as new; use github-rest, which reads the properties now; nothing was sent", n)
		}
	}
	return entries, observedAt, nil
}

// runAttempt reads GITHUB_RUN_ATTEMPT: only ASCII digits that strconv.Atoi reads without error (D20).
func runAttempt(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (r *setPropsRun) run(ctx context.Context) (int, error) {
	o := r.o
	entries, observedAt, err := r.localChecks()
	if err != nil {
		return 2, err
	}
	// step 2: the clock is read once, here, before the file is read (D11)
	if observedAt == "" {
		observedAt = r.d.Now().UTC().Format(observedAtLayout)
	}
	// step 3: the entries, the filter, the empty set
	if o.File != nil {
		b, err := r.d.ReadFile(*o.File)
		if err != nil {
			return 2, err
		}
		if entries, err = parsePropertiesFile(b, propertiesFormat(*o.Format)); err != nil {
			return 2, err
		}
	}
	entries, unmatched := filterEntries(entries, o.IncludeKeys)
	for _, g := range unmatched {
		r.line("--include-key %s matches no property of the input", quoteName(g))
	}
	if len(entries) == 0 && !o.AllowEmpty {
		return 2, refusef("no property to send (after --include-key and null values); nothing was sent; pass --allow-empty to clear the set")
	}
	// step 4: the call
	in := &rearm.SetPropertiesInput{VcsUri: o.VcsUri, Component: o.Component, Properties: entries, ObservedAt: &observedAt}
	if o.AllowEmpty {
		allow := true
		in.AllowEmpty = &allow
	}
	res, err := r.call(ctx, in)
	// step 5: the JSON, the lines, the exit code
	props := make([]syncPropJSON, 0, len(entries))
	for _, e := range entries {
		props = append(props, syncPropJSON{Key: e.Key, Value: e.Value})
	}
	doc := setPropsJSON{
		VcsUri:      o.VcsUri,
		Component:   o.Component,
		ObservedAt:  observedAt,
		IncludeKeys: append([]string{}, o.IncludeKeys...),
		AllowEmpty:  o.AllowEmpty,
		Properties:  props,
	}
	if err != nil || res == nil {
		fail := r.failure(err)
		doc.Result = setPropsResultFailed
		doc.Error = &fail
		r.printJSON(doc)
		r.line("%s", fail)
		return 1, nil
	}
	outcome, source, uri := res.Outcome, res.Source, res.RepositoryUri
	doc.Result = setPropsResultOK
	doc.Outcome, doc.Source, doc.RepositoryUri = &outcome, &source, &uri
	r.printJSON(doc)
	r.line("%s: %s, source %s, %d properties", safeText(uri), safeText(string(outcome)), safeText(string(source)), len(entries))
	if source != rearm.PropertySourceCiFederated && o.AuthMode != nil && o.AuthMode() == authGitHubOIDC {
		r.line("the write was stored as %s, not CI_FEDERATED: ReARM stores CI_FEDERATED only for the repository's own identity, admitted by a trust rule granting READ_WRITE or more, writing from the base branch of every component, outside a pull_request event", safeText(string(source)))
	}
	return 0, nil
}

// call sends the input and on an HTTP 429 waits its Retry-After (30 s when absent, at most 120 s) and
// resends the identical input, at most 3 times (D12).
func (r *setPropsRun) call(ctx context.Context, in *rearm.SetPropertiesInput) (*setPropsAnswer, error) {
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
		r.line("ReARM rate limit; waiting %d s (retry %d of %d)", int(wait/time.Second), retry+1, syncRetriesPerCall)
		r.d.Sleep(wait)
	}
}

// failure is the line of a sent call that failed, without its prefix, in the order of D18.
func (r *setPropsRun) failure(err error) string {
	if err == nil {
		return "the call to ReARM failed: " + setPropsNoResult + "; it may or may not have been written; running again is safe"
	}
	msg := describeError(err)
	if isFieldUndefinedError(err) || strings.Contains(msg, "not available on the programmatic endpoint") {
		return setPropsTooOld
	}
	if strings.Contains(msg, "Not authorized") {
		return setPropsNotAuthorized
	}
	var gqlErrs rearm.GraphQLErrors
	if errors.As(err, &gqlErrs) {
		hint := ""
		for _, e := range gqlErrs {
			if e.Message == "properties: more than 200 entries" || e.Message == "properties: more than 100 different keys" {
				hint = "; send fewer keys with --include-key"
			}
		}
		return "ReARM refused the write: " + safeText(msg) + hint + "; nothing was written"
	}
	return "the call to ReARM failed: " + safeText(msg) + "; it may or may not have been written; running again is safe"
}

func (r *setPropsRun) printJSON(doc setPropsJSON) {
	b, err := asciiJSON(doc)
	if err != nil {
		r.line("the output could not be encoded: %s", safeText(err.Error()))
		return
	}
	r.d.Stdout.Write(append(b, '\n'))
}
