package cmd

// The pure functions of setproperties (task CPROP-21, design CPROP-10 round 4 section 4.2): T-1004 to
// T-1011, T-1008's FIFO cells are in propertiesFile_unix_test.go.

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/pflag"
)

// pv is one entry as a test writes it.
type pv struct{ k, v string }

func pvs(entries []*rearm.RepositoryPropertyInput) []pv {
	out := []pv{}
	for _, e := range entries {
		out = append(out, pv{e.Key, e.Value})
	}
	return out
}

func spFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "setproperties", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func refusalLine(err error) string {
	var r *setPropsRefusal
	if errors.As(err, &r) {
		return r.line
	}
	if err == nil {
		return "<nil>"
	}
	return "not a refusal: " + err.Error()
}

// T-1004
func TestSetPropsParsePropertyFlag(t *testing.T) {
	ok := []struct {
		n    int
		s    string
		want pv
	}{
		{1, "team=core", pv{"team", "core"}},
		{2, "note=a,b", pv{"note", "a,b"}},
		{3, "url=https://x/?a=b", pv{"url", "https://x/?a=b"}},
		{4, "k==v", pv{"k", "=v"}},
		{5, "k=", pv{"k", ""}},
		{6, "k= spaced ", pv{"k", " spaced "}},
	}
	for _, c := range ok {
		e, err := parsePropertyFlag(c.n, c.s)
		if err != nil || (pv{e.Key, e.Value}) != c.want {
			t.Errorf("%q: %v %v, want %v", c.s, e, err, c.want)
		}
	}
	bad := []struct {
		n    int
		s    string
		want string
	}{
		{7, "=secretvalue", "--property #7 has an empty key"},
		{8, "secretvalue", "--property #8 must be key=value"},
		{9, "", "--property #9 must be key=value"},
	}
	for _, c := range bad {
		e, err := parsePropertyFlag(c.n, c.s)
		got := refusalLine(err)
		if e != nil || got != c.want || strings.Contains(got, "secretvalue") {
			t.Errorf("%q: %v %q, want %q", c.s, e, got, c.want)
		}
	}
}

// T-1005
func TestSetPropsFlagTypes(t *testing.T) {
	parse := func(args ...string) ([]string, []string) {
		t.Helper()
		setPropsProperties, setPropsIncludeKeys = nil, nil
		f := setPropertiesCmd.Flags()
		for _, name := range []string{"property", "include-key"} {
			fl := f.Lookup(name)
			fl.Value.(pflag.SliceValue).Replace(nil)
			fl.Changed = false
		}
		if err := f.Parse(args); err != nil {
			t.Fatal(err)
		}
		return append([]string{}, setPropsProperties...), append([]string{}, setPropsIncludeKeys...)
	}
	t.Cleanup(func() { parse() })
	if got, _ := parse("--property", "a=1,b=2"); !reflect.DeepEqual(got, []string{"a=1,b=2"}) {
		t.Errorf("one flag: %q", got)
	}
	if got, _ := parse("--property", "a=1", "--property", "b=2"); !reflect.DeepEqual(got, []string{"a=1", "b=2"}) {
		t.Errorf("two flags: %q", got)
	}
	if _, got := parse("--include-key", "x,y"); !reflect.DeepEqual(got, []string{"x,y"}) {
		t.Errorf("glob: %q", got)
	}
	for _, name := range []string{"property", "include-key"} {
		if typ := setPropertiesCmd.Flags().Lookup(name).Value.Type(); typ != "stringArray" {
			t.Errorf("%s is %s", name, typ)
		}
	}
	// one-field cell: a StringSlice would split the value at its comma
	var slice []string
	fs := pflag.NewFlagSet("x", pflag.ContinueOnError)
	fs.StringSliceVar(&slice, "property", nil, "")
	_ = fs.Parse([]string{"--property", "a=1,b=2"})
	if reflect.DeepEqual(slice, []string{"a=1,b=2"}) {
		t.Errorf("the StringSlice cell does not fail: %q", slice)
	}
}

const (
	restDoc  = "--propertiesfile is not a github-rest document: "
	eventDoc = "--propertiesfile is not a github-event document: "
	sent     = "; nothing was sent"
)

type fileCell struct {
	name string
	in   []byte
	want []pv   // entries when accepted
	line string // the refusal line otherwise
}

func runFileCells(t *testing.T, format propertiesFormat, cells []fileCell) {
	t.Helper()
	for _, c := range cells {
		entries, err := parsePropertiesFile(c.in, format)
		if c.line != "" {
			if got := refusalLine(err); got != c.line || entries != nil {
				t.Errorf("%s: %q %v\nwant %q", c.name, got, entries, c.line)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(pvs(entries), c.want) {
			t.Errorf("%s: %v %v, want %v", c.name, pvs(entries), err, c.want)
		}
	}
}

func restElem(value string) []byte {
	return []byte(`[{"property_name":"a","value":` + value + `}]`)
}

// T-1006
func TestSetPropsParseGithubRest(t *testing.T) {
	notString := restDoc + "element 0: the value is not a string, null or an array of strings" + sent
	runFileCells(t, propertiesFormatGithubRest, []fileCell{
		{"rest-basic", spFixture(t, "rest-basic.json"), []pv{{"team", "core"}, {"lang", "java"}, {"lang", "ts"}}, ""},
		{"rest-empty", spFixture(t, "rest-empty.json"), []pv{}, ""},
		{"null", spFixture(t, "null.json"), nil, restDoc + "null (the source was not available)" + sent},
		{"error-object", spFixture(t, "error-object.json"), nil, restDoc + "an object, not an array (a GitHub error answer?)" + sent},
		{"{}", []byte(`{}`), nil, restDoc + "an object, not an array (a GitHub error answer?)" + sent},
		{"rest-comma", spFixture(t, "rest-comma.json"), []pv{{"note", "a, b"}, {"url", "https://x/?a=b,c"}}, ""},
		{`["x"]`, []byte(`["x"]`), nil, restDoc + "element 0: not an object" + sent},
		{"no property_name", []byte(`[{"value":"1"}]`), nil, restDoc + "element 0: property_name is missing" + sent},
		{"empty property_name", []byte(`[{"property_name":"","value":"1"}]`), nil, restDoc + "element 0: property_name is empty" + sent},
		{"number property_name", []byte(`[{"property_name":5,"value":"1"}]`), nil, restDoc + "element 0: property_name is not a string" + sent},
		{"value 5", restElem(`5`), nil, notString},
		{"value true", restElem(`true`), nil, notString},
		{"value object", restElem(`{"a":1}`), nil, notString},
		{"array with null", restElem(`["a",null]`), nil, notString},
		{"array with number", restElem(`["a",2]`), nil, notString},
		{"value twice", []byte(`[{"property_name":"a","value":"1","value":"2"}]`), nil, restDoc + `element 0: the member "value" appears twice` + sent},
		{"name twice", []byte(`[{"property_name":"a","value":"1"},{"property_name":"a","value":"2"}]`), nil, restDoc + `the property "a" appears twice` + sent},
		{"extra member", []byte(`[{"property_name":"a","value":"1","extra":{"x":[1]}}]`), []pv{{"a", "1"}}, ""},
		{"two values", []byte(`[] []`), nil, restDoc + "more than one JSON value" + sent},
		{"cut short", []byte(`[`), nil, restDoc + "not JSON" + sent},
		{"zero bytes", []byte{}, nil, restDoc + "not JSON" + sent},
		{"BOM", append([]byte("\xef\xbb\xbf"), "[]"...), nil, restDoc + "not JSON" + sent},
		// beyond the table: the element index and a value missing
		{"second element", []byte(`[{"property_name":"a","value":"1"},{"property_name":"b"}]`), nil, restDoc + "element 1: value is missing" + sent},
		{"trailing garbage", []byte(`[] x`), nil, restDoc + "not JSON" + sent},
		{"string", []byte(`"x"`), nil, restDoc + "a string, not an array" + sent},
	})
}

// T-1007
func TestSetPropsParseGithubEvent(t *testing.T) {
	refusedValue := func(name string) string {
		return eventDoc + "property \"" + name + "\": the value is not a string, null or an array of strings" + sent
	}
	runFileCells(t, propertiesFormatGithubEvent, []fileCell{
		{"event-basic", spFixture(t, "event-basic.json"), []pv{{"team", "core"}, {"lang", "java"}, {"lang", "ts"}}, ""},
		{"event-empty", spFixture(t, "event-empty.json"), []pv{}, ""},
		{"null", spFixture(t, "null.json"), nil, eventDoc + "null (the source was not available)" + sent},
		{"rest-empty", spFixture(t, "rest-empty.json"), nil, eventDoc + "an array, not an object" + sent},
		{"error-object", spFixture(t, "error-object.json"), nil, eventDoc + "looks like a GitHub error answer (message and documentation_url)" + sent},
		{"message only", []byte(`{"message":"hello"}`), []pv{{"message", "hello"}}, ""},
		{"documentation_url only", []byte(`{"documentation_url":"x"}`), []pv{{"documentation_url", "x"}}, ""},
		{"team twice", []byte(`{"team":"a","team":"b"}`), nil, eventDoc + `the property "team" appears twice` + sent},
		{"empty name", []byte(`{"":"x"}`), nil, eventDoc + "a property with an empty name" + sent},
		{"value 5", []byte(`{"a":5}`), nil, refusedValue("a")},
		{"value true", []byte(`{"a":true}`), nil, refusedValue("a")},
		{"value object", []byte(`{"a":{}}`), nil, refusedValue("a")},
		{"array with null", []byte(`{"a":["a",null]}`), nil, refusedValue("a")},
		{"empty array", []byte(`{"a":[]}`), []pv{}, ""},
		{"document order", []byte(`{"z":"1","a":"2","m":["3","4"]}`), []pv{{"z", "1"}, {"a", "2"}, {"m", "3"}, {"m", "4"}}, ""},
	})
	// one-field cell: the same bytes under github-rest are the object refusal
	if got := refusalLine(func() error {
		_, err := parsePropertiesFile(spFixture(t, "event-basic.json"), propertiesFormatGithubRest)
		return err
	}()); got != restDoc+"an object, not an array (a GitHub error answer?)"+sent {
		t.Errorf("event bytes under github-rest: %q", got)
	}
}

// T-1008 (the cells that need no FIFO)
func TestSetPropsReadFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := readPropertiesFile(filepath.Join(dir, "missing.json")); refusalLine(err) != "cannot read --propertiesfile: it does not exist; nothing was sent" {
		t.Errorf("missing: %q", refusalLine(err))
	}
	if _, err := readPropertiesFile(dir); refusalLine(err) != "--propertiesfile is not a regular file; nothing was sent" {
		t.Errorf("directory: %q", refusalLine(err))
	}
	exact := append(append([]byte("["), bytes.Repeat([]byte(" "), propsFileMaxBytes-2)...), ']')
	b, err := readPropertiesFile(write("exact.json", exact))
	if err != nil || len(b) != 1048576 {
		t.Fatalf("1 048 576 bytes: %d %v", len(b), err)
	}
	if entries, err := parsePropertiesFile(b, propertiesFormatGithubRest); err != nil || len(entries) != 0 {
		t.Errorf("1 048 576 bytes parsed: %v %v", entries, err)
	}
	over := append(append([]byte("["), bytes.Repeat([]byte(" "), propsFileMaxBytes-1)...), ']')
	if _, err := readPropertiesFile(write("over.json", over)); refusalLine(err) != "--propertiesfile is larger than 1 MiB; nothing was sent" {
		t.Errorf("1 048 577 bytes: %q", refusalLine(err))
	}
	if _, err := readPropertiesFile(write("ff.json", []byte("[{\"property_name\":\"a\",\"value\":\"\xff\"}]"))); refusalLine(err) != "--propertiesfile is not UTF-8 text; nothing was sent" {
		t.Errorf("0xff: %q", refusalLine(err))
	}
	target, err := filepath.Abs(filepath.Join("testdata", "setproperties", "rest-basic.json"))
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symlink here: %v", err)
	}
	b, err = readPropertiesFile(link)
	entries, perr := parsePropertiesFile(b, propertiesFormatGithubRest)
	if err != nil || perr != nil || !reflect.DeepEqual(pvs(entries), []pv{{"team", "core"}, {"lang", "java"}, {"lang", "ts"}}) {
		t.Errorf("symlink: %v %v %v", pvs(entries), err, perr)
	}
}

// T-1009
func TestSetPropsFilterEntries(t *testing.T) {
	in := []*rearm.RepositoryPropertyInput{{Key: "team", Value: "core"}, {Key: "tier", Value: "1"}, {Key: "tier_x", Value: "2"}, {Key: "owner", Value: "me"}}
	cases := []struct {
		globs     []string
		want      []pv
		unmatched []string
	}{
		{nil, []pv{{"team", "core"}, {"tier", "1"}, {"tier_x", "2"}, {"owner", "me"}}, nil},
		{[]string{"team", "tier*"}, []pv{{"team", "core"}, {"tier", "1"}, {"tier_x", "2"}}, nil},
		{[]string{"Team"}, []pv{}, []string{"Team"}},
		{[]string{"nope", "team"}, []pv{{"team", "core"}}, []string{"nope"}},
	}
	for _, c := range cases {
		got, unmatched := filterEntries(in, c.globs)
		if !reflect.DeepEqual(pvs(got), c.want) || !reflect.DeepEqual(unmatched, c.unmatched) {
			t.Errorf("%q: %v %q, want %v %q", c.globs, pvs(got), unmatched, c.want, c.unmatched)
		}
	}
}

// T-1010
func TestSetPropsParseObservedAt(t *testing.T) {
	ok := map[string]string{
		"2026-12-26T12:00:00Z":             "2026-12-26T12:00:00.000Z",
		"2026-12-26T13:00:00.123456+01:00": "2026-12-26T12:00:00.123Z",
		"2026-12-26T12:00:00.9999Z":        "2026-12-26T12:00:00.999Z",
	}
	for in, want := range ok {
		if got, err := parseObservedAt(in); err != nil || got != want {
			t.Errorf("%s: %q %v, want %s", in, got, err, want)
		}
	}
	for _, in := range []string{"2026-12-26 12:00:00", "2026-12-26", "yesterday"} {
		got, err := parseObservedAt(in)
		if got != "" || refusalLine(err) != "--observedat must be an RFC 3339 time such as 2026-12-26T12:00:00Z" {
			t.Errorf("%s: %q %q", in, got, refusalLine(err))
		}
	}
}

func sptr(s string) *string { return &s }

// T-1011; a flag not given is nil
func TestSetPropsCheckTarget(t *testing.T) {
	cases := []struct {
		vcsUri, component *string
		want              string
	}{
		{sptr("https://github.com/acme/api"), nil, "<nil>"},
		{nil, sptr("0b8f5c2e-1d2a-4c3b-9e4f-5a6b7c8d9e0f"), "<nil>"},
		{nil, sptr("0B8F5C2E-1D2A-4C3B-9E4F-5A6B7C8D9E0F"), "<nil>"},
		{sptr("https://github.com/acme/api"), sptr("0b8f5c2e-1d2a-4c3b-9e4f-5a6b7c8d9e0f"), "give --vcsuri or --component, not both"},
		{nil, nil, "give --vcsuri or --component"},
		{sptr("   "), nil, "--vcsuri is empty"},
		{nil, sptr("api-service"), "--component must be a component UUID (names are not resolved here)"},
	}
	for i, c := range cases {
		var before [2]string
		if c.vcsUri != nil {
			before[0] = *c.vcsUri
		}
		if c.component != nil {
			before[1] = *c.component
		}
		if got := refusalLine(checkTarget(c.vcsUri, c.component)); got != c.want {
			t.Errorf("cell %d: %q, want %q", i, got, c.want)
		}
		if (c.vcsUri != nil && *c.vcsUri != before[0]) || (c.component != nil && *c.component != before[1]) {
			t.Errorf("cell %d: a string changed", i)
		}
	}
}
