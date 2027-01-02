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

// The file reader and the pure transforms of `rearm setproperties` (task CPROP-21, design CPROP-10
// round 4, D4 and D6 to D11, sections 3.4 and 3.5): the --propertiesfile in GitHub's two shapes, the
// --property flags, the --include-key filter, --observedat and the target check.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	rearm "github.com/relizaio/rearm-client-go"
)

// propertiesFormat is the --propertiesformat value after the check (3.3); the format is never sniffed.
type propertiesFormat string

const (
	propertiesFormatGithubRest  propertiesFormat = "github-rest"
	propertiesFormatGithubEvent propertiesFormat = "github-event"
)

const (
	// propsFileMaxBytes is the largest file read (D6); one more byte is read to see a larger one.
	propsFileMaxBytes = 1048576
	// quoteNameMaxRunes is the server's key cap; a longer outside name is cut in a refusal (3.5).
	quoteNameMaxRunes = 75

	propsValueRefused = "the value is not a string, null or an array of strings"
)

// propsFileAfterStat is nil in production; a test sets it to run between steps 1 and 2 of D6.
var propsFileAfterStat func(path string)

// setPropsRefusal is a local refusal (exit 2): the 3.5 line without its prefix.
type setPropsRefusal struct{ line string }

func (e *setPropsRefusal) Error() string { return e.line }

func refusef(format string, a ...any) *setPropsRefusal {
	return &setPropsRefusal{line: fmt.Sprintf(format, a...)}
}

// quoteName is an outside name as a refusal prints it: its first 75 runes quoted with
// strconv.QuoteToASCII, followed by "..." when it was longer (F-5).
func quoteName(s string) string {
	n := 0
	for i := range s {
		if n == quoteNameMaxRunes {
			return strconv.QuoteToASCII(s[:i]) + "..."
		}
		n++
	}
	return strconv.QuoteToASCII(s)
}

// readPropertiesFile reads the file whole under the limits of D6, in its fixed order: the type before
// the open, an open that does not wait, the open file checked again, a bounded read, then UTF-8.
func readPropertiesFile(p string) ([]byte, error) {
	before, err := os.Stat(p)
	if err != nil {
		return nil, fileReadRefusal(err)
	}
	if !before.Mode().IsRegular() {
		return nil, refusef("--propertiesfile is not a regular file; nothing was sent")
	}
	if propsFileAfterStat != nil {
		propsFileAfterStat(p)
	}
	f, err := os.OpenFile(p, os.O_RDONLY|openNonBlock, 0)
	if err != nil {
		return nil, fileReadRefusal(err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, fileReadRefusal(err)
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, refusef("--propertiesfile is not a regular file; nothing was sent")
	}
	b, err := io.ReadAll(io.LimitReader(f, propsFileMaxBytes+1))
	if err != nil {
		return nil, fileReadRefusal(err)
	}
	if len(b) > propsFileMaxBytes {
		return nil, refusef("--propertiesfile is larger than 1 MiB; nothing was sent")
	}
	if !utf8.Valid(b) {
		return nil, refusef("--propertiesfile is not UTF-8 text; nothing was sent")
	}
	return b, nil
}

func fileReadRefusal(err error) *setPropsRefusal {
	if errors.Is(err, fs.ErrNotExist) {
		return refusef("cannot read --propertiesfile: it does not exist; nothing was sent")
	}
	return refusef("cannot read --propertiesfile: %s; nothing was sent", safeText(err.Error()))
}

// parsePropertiesFile turns the bytes of a file into entries in document order (D7, D8, 3.4); a
// refusal carries the whole 3.5 line.
func parsePropertiesFile(b []byte, format propertiesFormat) ([]*rearm.RepositoryPropertyInput, error) {
	entries, what := parseDocument(b, format)
	if what != "" {
		return nil, refusef("--propertiesfile is not a %s document: %s; nothing was sent", format, what)
	}
	return entries, nil
}

// parseDocument answers the entries, or the 3.4 text of the refusal.
func parseDocument(b []byte, format propertiesFormat) ([]*rearm.RepositoryPropertyInput, string) {
	dec := json.NewDecoder(bytes.NewReader(b))
	var doc json.RawMessage
	if err := dec.Decode(&doc); err != nil {
		return nil, "not JSON"
	}
	if rest := bytes.TrimLeft(b[dec.InputOffset():], " \t\r\n"); len(rest) > 0 {
		var second json.RawMessage
		if json.NewDecoder(bytes.NewReader(rest)).Decode(&second) == nil {
			return nil, "more than one JSON value"
		}
		return nil, "not JSON"
	}
	kind := jsonKind(doc)
	if kind == "null" {
		return nil, "null (the source was not available)"
	}
	switch format {
	case propertiesFormatGithubRest:
		switch kind {
		case "array":
			return parseRestArray(doc)
		case "object":
			return nil, "an object, not an array (a GitHub error answer?)"
		default:
			return nil, "a " + kind + ", not an array"
		}
	default:
		switch kind {
		case "object":
			return parseEventObject(doc)
		case "array":
			return nil, "an array, not an object"
		default:
			return nil, "a " + kind + ", not an object"
		}
	}
}

// jsonKind names the type of one valid JSON value.
func jsonKind(v json.RawMessage) string {
	t := bytes.TrimLeft(v, " \t\r\n")
	switch t[0] {
	case 'n':
		return "null"
	case '[':
		return "array"
	case '{':
		return "object"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	default:
		return "number"
	}
}

type jsonMember struct {
	name  string
	value json.RawMessage
}

// objectMembers lists the members of one valid JSON object in document order and answers the first
// name that appears twice ("" when none); Go's map decoding would keep only the last of the two.
func objectMembers(obj json.RawMessage) ([]jsonMember, string, bool) {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if _, err := dec.Token(); err != nil {
		return nil, "", false
	}
	var members []jsonMember
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, "", false
		}
		name, ok := tok.(string)
		if !ok {
			return nil, "", false
		}
		if seen[name] {
			return nil, name, true
		}
		seen[name] = true
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, "", false
		}
		members = append(members, jsonMember{name: name, value: v})
	}
	return members, "", true
}

// propertyValues reads a value as GitHub gives it: a string is one value, null none, an array one per
// element; anything else is refused (ok false).
func propertyValues(v json.RawMessage) ([]string, bool) {
	switch jsonKind(v) {
	case "null":
		return nil, true
	case "string":
		var s string
		if json.Unmarshal(v, &s) != nil {
			return nil, false
		}
		return []string{s}, true
	case "array":
		var elems []json.RawMessage
		if json.Unmarshal(v, &elems) != nil {
			return nil, false
		}
		out := make([]string, 0, len(elems))
		for _, e := range elems {
			if jsonKind(e) != "string" {
				return nil, false
			}
			var s string
			if json.Unmarshal(e, &s) != nil {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

func appendValues(out []*rearm.RepositoryPropertyInput, key string, values []string) []*rearm.RepositoryPropertyInput {
	for _, v := range values {
		out = append(out, &rearm.RepositoryPropertyInput{Key: key, Value: v})
	}
	return out
}

// parseRestArray reads the answer of GET /repos/{owner}/{repo}/properties/values.
func parseRestArray(doc json.RawMessage) ([]*rearm.RepositoryPropertyInput, string) {
	var elems []json.RawMessage
	if json.Unmarshal(doc, &elems) != nil {
		return nil, "not JSON"
	}
	out := []*rearm.RepositoryPropertyInput{}
	names := map[string]bool{}
	for i, e := range elems {
		if jsonKind(e) != "object" {
			return nil, fmt.Sprintf("element %d: not an object", i)
		}
		members, twice, ok := objectMembers(e)
		if !ok {
			return nil, "not JSON"
		}
		if twice != "" {
			return nil, fmt.Sprintf("element %d: the member %s appears twice", i, quoteName(twice))
		}
		var nameRaw, valueRaw json.RawMessage
		for _, m := range members {
			switch m.name {
			case "property_name":
				nameRaw = m.value
			case "value":
				valueRaw = m.value
			}
		}
		if nameRaw == nil {
			return nil, fmt.Sprintf("element %d: property_name is missing", i)
		}
		if jsonKind(nameRaw) != "string" {
			return nil, fmt.Sprintf("element %d: property_name is not a string", i)
		}
		var name string
		if json.Unmarshal(nameRaw, &name) != nil {
			return nil, "not JSON"
		}
		if name == "" {
			return nil, fmt.Sprintf("element %d: property_name is empty", i)
		}
		if valueRaw == nil {
			return nil, fmt.Sprintf("element %d: value is missing", i)
		}
		values, ok := propertyValues(valueRaw)
		if !ok {
			return nil, fmt.Sprintf("element %d: %s", i, propsValueRefused)
		}
		if names[name] {
			return nil, fmt.Sprintf("the property %s appears twice", quoteName(name))
		}
		names[name] = true
		out = appendValues(out, name, values)
	}
	return out, ""
}

// parseEventObject reads the object github.event.repository.custom_properties.
func parseEventObject(doc json.RawMessage) ([]*rearm.RepositoryPropertyInput, string) {
	members, twice, ok := objectMembers(doc)
	if !ok {
		return nil, "not JSON"
	}
	if twice != "" {
		return nil, fmt.Sprintf("the property %s appears twice", quoteName(twice))
	}
	var hasMessage, hasDocURL bool
	for _, m := range members {
		if m.name == "" {
			return nil, "a property with an empty name"
		}
		hasMessage = hasMessage || m.name == "message"
		hasDocURL = hasDocURL || m.name == "documentation_url"
	}
	if hasMessage && hasDocURL {
		return nil, "looks like a GitHub error answer (message and documentation_url)"
	}
	out := []*rearm.RepositoryPropertyInput{}
	for _, m := range members {
		values, ok := propertyValues(m.value)
		if !ok {
			return nil, fmt.Sprintf("property %s: %s", quoteName(m.name), propsValueRefused)
		}
		out = appendValues(out, m.name, values)
	}
	return out, ""
}

// parsePropertyFlag splits the n-th (1-based) --property at its first '=' (D4); a refusal prints
// the flag's position and nothing of its text (F-5).
func parsePropertyFlag(n int, s string) (*rearm.RepositoryPropertyInput, error) {
	i := strings.IndexByte(s, '=')
	if i < 0 {
		return nil, refusef("--property #%d must be key=value", n)
	}
	if i == 0 {
		return nil, refusef("--property #%d has an empty key", n)
	}
	return &rearm.RepositoryPropertyInput{Key: s[:i], Value: s[i+1:]}, nil
}

// filterEntries keeps the entries whose key matches a glob (every entry without globs) and answers
// the globs that matched no key of the input, in flag order (D9).
func filterEntries(entries []*rearm.RepositoryPropertyInput, globs []string) ([]*rearm.RepositoryPropertyInput, []string) {
	kept := []*rearm.RepositoryPropertyInput{}
	for _, e := range entries {
		if keyKept(e.Key, globs) {
			kept = append(kept, e)
		}
	}
	var unmatched []string
	for _, g := range globs {
		found := false
		for _, e := range entries {
			if ok, _ := path.Match(g, e.Key); ok {
				found = true
				break
			}
		}
		if !found {
			unmatched = append(unmatched, g)
		}
	}
	return kept, unmatched
}

// parseObservedAt reads --observedat (RFC 3339, any offset) as the UTC instant sent (D11).
func parseObservedAt(s string) (string, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return "", refusef("--observedat must be an RFC 3339 time such as 2026-12-26T12:00:00Z")
	}
	return t.UTC().Format(observedAtLayout), nil
}

// checkTarget is D3: exactly one of --vcsuri (not blank) and --component (a UUID); nil is a flag not
// given. Both strings are sent as given.
func checkTarget(vcsUri, component *string) error {
	switch {
	case vcsUri == nil && component == nil:
		return refusef("give --vcsuri or --component")
	case vcsUri != nil && component != nil:
		return refusef("give --vcsuri or --component, not both")
	case vcsUri != nil && strings.TrimSpace(*vcsUri) == "":
		return refusef("--vcsuri is empty")
	case component != nil && !isUUID(strings.ToLower(*component)):
		return refusef("--component must be a component UUID (names are not resolved here)")
	}
	return nil
}
