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

package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// Strict parse of devops replacetags on image blocks: a block header (image: with no value) is
// judged by the block rule alone. It passes only when every line of its block is read and the
// block names a listed image (its repository value, joined with its registry value), or names
// none and holds only pull keys; a gathered block the tag source has no digest for still fails.
// A file strict parse could not read to its end fails too.

const strictChildArgsEnv = "REARM_TEST_REPLACETAGS_STRICT_ARGS"

const strictFailureTail = "cannot find artifact in substitution map: \n\t"

const strictNotReadTail = "cannot read this line of an image block: \n\t"

// runReplaceTagsChild runs devops replacetags through the real command in a child process (a
// strict failure ends the process) and returns its exit code and both streams. The child gets an
// empty HOME and none of the caller's REARM_ variables.
func runReplaceTagsChild(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	argv, err := json.Marshal(append([]string{"devops", "replacetags", "--provenance=false"}, args...))
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "REARM_") && !strings.HasPrefix(kv, "HOME=") {
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+t.TempDir(), strictChildArgsEnv+"="+string(argv))
	child := exec.Command(os.Args[0], "-test.run=^TestReplaceTagsStrictChild$")
	child.Env = env
	var stdout, stderr strings.Builder
	child.Stdout, child.Stderr = &stdout, &stderr
	runErr := child.Run()
	code := 0
	if runErr != nil {
		ee, ok := runErr.(*exec.ExitError)
		if !ok {
			t.Fatalf("%v: the child did not run: %v", args, runErr)
		}
		code = ee.ExitCode()
	}
	return code, stdout.String(), stderr.String()
}

// TestReplaceTagsStrictChild is the child of runReplaceTagsChild; without its variable it does nothing.
func TestReplaceTagsStrictChild(t *testing.T) {
	args := os.Getenv(strictChildArgsEnv)
	if args == "" {
		return
	}
	var argv []string
	if err := json.Unmarshal([]byte(args), &argv); err != nil {
		os.Exit(4)
	}
	os.Args = append([]string{os.Args[0]}, argv...)
	cmd.Execute()
	os.Exit(0)
}

func readStrictFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return string(b)
}

// T-4750: the default mode writes, for the block shapes the fix touches, exactly the bytes it
// wrote before the fix (the test passes on the base commit too).
func TestReplaceTagsStrictBlocksDefaultModeUnchanged(t *testing.T) {
	var replaceTagsVars cmd.ReplaceTagsVars
	replaceTagsVars.TagSourceFile = "mafia_tag_source_cdx.json"
	replaceTagsVars.TypeVal = "cyclonedx"
	replaceTagsVars.Infile = "values_strict_blocks.yaml"

	got := cmd.ReplaceTags(replaceTagsVars)
	want := readStrictFixture(t, "expected_values_strict_blocks.yaml")
	if got != want {
		t.Fatalf("replaced text differs\nwant:\n%s\ngot:\n%s", want, got)
	}
}

// T-4751: a block without registry naming a known image and a header over pullPolicy no longer
// fail strict parse, and strict writes the default mode's bytes.
func TestReplaceTagsStrictBlockWithoutRegistryKnownImagePasses(t *testing.T) {
	code, stdout, stderr := runReplaceTagsChild(t, "--tagsource", "mafia_tag_source_cdx.json", "--infile", "values_strict_blocks.yaml", "--parsemode", "strict")
	if code != 0 {
		t.Fatalf("want exit 0, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if want := readStrictFixture(t, "expected_values_strict_blocks.yaml"); stdout != want {
		t.Fatalf("stdout differs\nwant:\n%s\ngot:\n%s", want, stdout)
	}
}

// T-4752: strict still fails on an unknown image in every block shape, as today on the one-line
// form, and on a block the tag source has no digest for; the message names the repository: line.
func TestReplaceTagsStrictUnknownImageStillFails(t *testing.T) {
	for _, c := range []struct {
		name  string
		args  []string
		named string
	}{
		{"(a) block without registry", []string{"--tagsource", "mafia_tag_source_cdx.json", "--infile", "values_strict_unknown_block.yaml"}, "repository: example/unknown"},
		{"(b) block with registry, tag and digest", []string{"--tagsource", "mafia_tag_source_cdx.json", "--infile", "values_strict_unknown_registry_block.yaml"}, "repository: example/unknown"},
		{"(c) one line", []string{"--tagsource", "mafia_tag_source_cdx.json", "--infile", "values_strict_unknown_line.yaml"}, "image: example/unknown:1.0"},
		{"(d) listed without a digest", []string{"--tagsource", "strict_nodigest_source.txt", "--type", "text", "--infile", "values_strict_nodigest_block.yaml"}, "repository: example/nodigest"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, stdout, stderr := runReplaceTagsChild(t, append(c.args, "--parsemode", "strict")...)
			if code != 1 {
				t.Fatalf("want exit 1, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
			}
			if want := strictFailureTail + c.named + "\n"; !strings.HasSuffix(stdout, want) {
				t.Fatalf("stdout must end with %q, got %q", want, stdout)
			}
		})
	}
}

// T-4753: an image: header that names no image (over pullPolicy only, or with nothing under it)
// does not fail strict parse.
func TestReplaceTagsStrictHeaderWithoutImagePasses(t *testing.T) {
	code, stdout, stderr := runReplaceTagsChild(t, "--tagsource", "mafia_tag_source_cdx.json", "--infile", "values_strict_headers.yaml", "--parsemode", "strict")
	if code != 0 {
		t.Fatalf("want exit 0, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	want := "ui:\n  image:\n    pullPolicy: Always\njob:\n  image:\nlast: 1\n"
	if stdout != want {
		t.Fatalf("stdout differs\nwant:\n%q\ngot:\n%q", want, stdout)
	}
}

// T-4754: strict is recognised in any case; simple in another case still runs as extended.
func TestReplaceTagsStrictModeAnyCaseSimpleUnchanged(t *testing.T) {
	code, stdout, stderr := runReplaceTagsChild(t, "--tagsource", "mafia_tag_source_cdx.json", "--infile", "values_strict_unknown_line.yaml", "--parsemode", "STRICT")
	if code != 1 {
		t.Fatalf("STRICT: want exit 1, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if want := strictFailureTail + "image: example/unknown:1.0\n"; !strings.HasSuffix(stdout, want) {
		t.Fatalf("STRICT: stdout must end with %q, got %q", want, stdout)
	}

	code, stdout, stderr = runReplaceTagsChild(t, "--tagsource", "mafia_tag_source_cdx.json", "--infile", "values_strict_blocks.yaml", "--parsemode", "Simple")
	if code != 0 {
		t.Fatalf("Simple: want exit 0, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if want := readStrictFixture(t, "expected_values_strict_blocks.yaml"); stdout != want {
		t.Fatalf("Simple: stdout differs\nwant:\n%s\ngot:\n%s", want, stdout)
	}
}

// strictRefExpress is the line the default mode writes for a listed taleodor/mafia-express repository: line
const strictRefExpress = "repository: docker.io/taleodor/mafia-express:21.08.3@sha256:7205756e730e3c614f30509bdb33770f5816897abb49aa8308364fec1864882d"

// strictDoubleIndent doubles the leading blanks of every line; a line at column 0 stays there
func strictDoubleIndent(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		blanks := len(line) - len(strings.TrimLeft(line, " "))
		lines[i] = strings.Repeat(" ", blanks) + line
	}
	return strings.Join(lines, "\n")
}

// strictTwin writes the four-blank twin of a fixture (its leading blanks doubled) and returns its path
func strictTwin(t *testing.T, fixture string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), fixture)
	if err := os.WriteFile(path, []byte(strictDoubleIndent(readStrictFixture(t, fixture))), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// strictWithLines is the fixture's own bytes with the numbered lines (from 1) replaced by the given texts
func strictWithLines(t *testing.T, fixture string, replaced map[int]string) string {
	t.Helper()
	lines := strings.Split(readStrictFixture(t, fixture), "\n")
	for n, text := range replaced {
		if n < 1 || n >= len(lines) {
			t.Fatalf("%s has no line %d", fixture, n)
		}
		lines[n-1] = text
	}
	return strings.Join(lines, "\n")
}

// strictDefaultMode runs devops replacetags in the default mode in process (rig G) on a file
func strictDefaultMode(infile string) string {
	var replaceTagsVars cmd.ReplaceTagsVars
	replaceTagsVars.TagSourceFile = "mafia_tag_source_cdx.json"
	replaceTagsVars.TypeVal = "cyclonedx"
	replaceTagsVars.Infile = infile
	return cmd.ReplaceTags(replaceTagsVars)
}

// strictMustFail runs strict parse on a file and checks exit 1 and the end of stdout
func strictMustFail(t *testing.T, infile string, tail string) {
	t.Helper()
	code, stdout, stderr := runReplaceTagsChild(t, "--tagsource", "mafia_tag_source_cdx.json", "--infile", infile, "--parsemode", "strict")
	if code != 1 {
		t.Fatalf("%s: want exit 1, got %d\nstdout: %s\nstderr: %s", infile, code, stdout, stderr)
	}
	if !strings.HasSuffix(stdout, tail) {
		t.Fatalf("%s: stdout must end with %q, got %q", infile, tail, stdout)
	}
}

// strictMustPass runs strict parse on a file and checks exit 0 and stdout
func strictMustPass(t *testing.T, infile string, want string) {
	t.Helper()
	code, stdout, stderr := runReplaceTagsChild(t, "--tagsource", "mafia_tag_source_cdx.json", "--infile", infile, "--parsemode", "strict")
	if code != 0 {
		t.Fatalf("%s: want exit 0, got %d\nstdout: %s\nstderr: %s", infile, code, stdout, stderr)
	}
	if stdout != want {
		t.Fatalf("%s: stdout differs\nwant:\n%q\ngot:\n%q", infile, want, stdout)
	}
}

// T-4755: a block is found by indentation, whatever the collector gathers; a tab is not read; an
// outer block goes on after an inner one.
func TestReplaceTagsStrictBlockFoundByIndentation(t *testing.T) {
	notFound := strictFailureTail + "repository: example/unknown\n"
	for _, c := range []struct{ fixture, tail string }{
		{"values_strict_layout_four_registry.yaml", notFound},
		{"values_strict_layout_four.yaml", notFound},
		{"values_strict_layout_child_six.yaml", notFound},
		{"values_strict_layout_blank.yaml", notFound},
		{"values_strict_layout_comment.yaml", notFound},
		{"values_strict_layout_comment_zero.yaml", notFound},
		{"values_strict_layout_deeper.yaml", notFound},
		{"values_strict_layout_tab.yaml", strictNotReadTail + "image:\n"},
		{"values_strict_layout_nested.yaml", notFound},
	} {
		t.Run(c.fixture, func(t *testing.T) {
			strictMustFail(t, c.fixture, c.tail)
		})
	}
}

// T-4756: no listed image in a plain block is refused, in any of these layouts; strict writes the
// default mode's bytes.
func TestReplaceTagsStrictListedLayoutsPass(t *testing.T) {
	strictMustPass(t, "values_strict_layouts.yaml", readStrictFixture(t, "expected_values_strict_layouts.yaml"))
}

// strictEndTexts are the texts the fixtures of T-4758 and T-4759 give when the run passes
var strictEndTexts = map[string]string{
	"values_strict_end_sibling.yaml":      "api:\n  image:\n    repository: taleodor/mafia-express\n    tag: \"21.08.3@sha256:7205756e730e3c614f30509bdb33770f5816897abb49aa8308364fec1864882d\"\n  git:\n    repository: example/unknown\n",
	"values_strict_end_top.yaml":          "api:\n  image:\n    repository: taleodor/mafia-express\n    tag: \"21.08.3@sha256:7205756e730e3c614f30509bdb33770f5816897abb49aa8308364fec1864882d\"\nchart:\n  repository: example/unknown\n",
	"values_strict_end_sibling_four.yaml": "api:\n    image:\n        " + strictRefExpress + "\n        tag: latest\n    git:\n        repository: example/unknown\n",
	"values_strict_end_top_four.yaml":     "api:\n    image:\n        " + strictRefExpress + "\n        tag: latest\nchart:\n    repository: example/unknown\n",
	"values_strict_end_same_indent.yaml":  "svc:\n  image:\n  repository: example/unknown\n",
	"values_strict_end_gap.yaml":          "api:\n    image:\n        " + strictRefExpress + "\n        tag: latest\n\n# chart source\n    git:\n        repository: example/unknown\n",
	"values_strict_end_control.yaml":      "api:\n    image:\n        " + strictRefExpress + "\n        tag: latest\ndb:\n    image:\n        repository: example/unknown\n",
}

// T-4758: a block ends at the first content line not deeper than its header; a header with no
// block line passes; an empty line and a comment do not end a block.
func TestReplaceTagsStrictBlockEnds(t *testing.T) {
	for _, fixture := range []string{
		"values_strict_end_sibling.yaml",
		"values_strict_end_top.yaml",
		"values_strict_end_sibling_four.yaml",
		"values_strict_end_top_four.yaml",
		"values_strict_end_same_indent.yaml",
		"values_strict_end_gap.yaml",
	} {
		t.Run(fixture, func(t *testing.T) {
			strictMustPass(t, fixture, strictEndTexts[fixture])
		})
	}
}

// T-4759: after a block has ended, the next header is opened and its block judged.
func TestReplaceTagsStrictBlockEndsControl(t *testing.T) {
	strictMustFail(t, "values_strict_end_control.yaml", strictFailureTail+"repository: example/unknown\n")
}

// strictNotReadCases are the fixtures of T-4760 and the line each names
var strictNotReadCases = []struct{ name, named string }{
	{"key_double_quoted", `"repository": example/unknown`},
	{"key_single_quoted", `'repository': example/unknown`},
	{"key_blank_colon", `repository : example/unknown`},
	{"key_explicit", `? repository`},
	{"flow_mapping", `{repository: example/unknown, tag: "1.0"}`},
	{"merge", `<<: *base`},
	{"repository_twice", `repository: example/unknown`},
	{"repository_comment", `repository: example/unknown # was taleodor/mafia-express:21.08.3`},
	{"scalar_next_line", `example/unknown:1.0`},
	{"list_at_header", `- repository: example/unknown`},
	{"quote_left_open", `pullPolicy: "Always`},
	{"repository_folded", `repository: >-`},
	{"repository_quoted", `repository: "example/unknown"`},
	{"repository_anchor", `repository: &name example/unknown`},
	{"repository_continued", `/example/unknown`},
	{"placeholder", `tag: "$RELIZA{PROPERTY.tag:latest}"`},
}

// strictNotFoundCases are the fixtures of T-4761 and the line each names
var strictNotFoundCases = []struct{ name, named string }{
	{"other_value", "repository: example/unknown"},
	{"other_registry", "repository: taleodor/mafia-express"},
	{"name_key", "image:"},
	{"deeper_repository", "image:"},
	{"tag_only", "image:"},
}

// T-4760: a block is exempt only when every line is read, in the file's layout and in its four-blank twin.
func TestReplaceTagsStrictBlockNotRead(t *testing.T) {
	for _, c := range strictNotReadCases {
		fixture := "values_strict_notread_" + c.name + ".yaml"
		t.Run(c.name, func(t *testing.T) {
			strictMustFail(t, fixture, strictNotReadTail+c.named+"\n")
			strictMustFail(t, strictTwin(t, fixture), strictNotReadTail+c.named+"\n")
		})
	}
}

// T-4761: the image is judged by equality on the repository value (joined with the registry value),
// not by a listed name somewhere in the block; a block without repository: passes only over pull keys.
func TestReplaceTagsStrictBlockNotFound(t *testing.T) {
	for _, c := range strictNotFoundCases {
		fixture := "values_strict_notfound_" + c.name + ".yaml"
		t.Run(c.name, func(t *testing.T) {
			strictMustFail(t, fixture, strictFailureTail+c.named+"\n")
			strictMustFail(t, strictTwin(t, fixture), strictFailureTail+c.named+"\n")
		})
	}
}

// T-4762: blocks the rule reads, each naming a listed image or none, pass with the default mode's bytes.
func TestReplaceTagsStrictReadBlocksPass(t *testing.T) {
	strictMustPass(t, "values_strict_read.yaml", readStrictFixture(t, "expected_values_strict_read.yaml"))
}

// T-4763: the header of a block the block parser claims is judged by the rule too.
func TestReplaceTagsStrictClaimedBlockIsRead(t *testing.T) {
	strictMustFail(t, "values_strict_claimed_second_key.yaml", strictNotReadTail+`"repository": example/unknown`+"\n")
}

// T-4757: the default mode gives, byte for byte, the text it gave before the block rule, on every
// fixture the rule looks at (the test passes on the base commit too).
func TestReplaceTagsStrictFixturesDefaultModeUnchanged(t *testing.T) {
	express := "docker.io/taleodor/mafia-express:21.08.3@sha256:7205756e730e3c614f30509bdb33770f5816897abb49aa8308364fec1864882d"
	check := func(t *testing.T, infile string, want string) {
		t.Helper()
		if got := strictDefaultMode(infile); got != want {
			t.Fatalf("%s: replaced text differs\nwant:\n%q\ngot:\n%q", infile, want, got)
		}
	}
	t.Run("layouts", func(t *testing.T) {
		check(t, "values_strict_layouts.yaml", readStrictFixture(t, "expected_values_strict_layouts.yaml"))
	})
	for _, fixture := range []string{
		"values_strict_layout_four_registry.yaml",
		"values_strict_layout_four.yaml",
		"values_strict_layout_child_six.yaml",
		"values_strict_layout_blank.yaml",
		"values_strict_layout_comment.yaml",
		"values_strict_layout_comment_zero.yaml",
		"values_strict_layout_deeper.yaml",
		"values_strict_layout_tab.yaml",
	} {
		t.Run(fixture, func(t *testing.T) {
			check(t, fixture, readStrictFixture(t, fixture))
		})
	}
	t.Run("values_strict_layout_nested.yaml", func(t *testing.T) {
		check(t, "values_strict_layout_nested.yaml", strictWithLines(t, "values_strict_layout_nested.yaml", map[int]string{5: "                repository: " + express}))
	})
	for fixture, want := range strictEndTexts {
		t.Run(fixture, func(t *testing.T) {
			check(t, fixture, want)
		})
	}
	notReadLines := map[string]map[int]string{
		"repository_twice":     {3: "    " + strictRefExpress},
		"repository_continued": {3: "    " + strictRefExpress},
		"placeholder":          {3: "    " + strictRefExpress, 4: `    tag: "latest"`},
		"repository_comment":   {3: "    repository: example/unknown # was " + express},
	}
	notFoundLines := map[string]map[int]string{
		"other_value":    {4: "    tag: " + express},
		"other_registry": {4: "    " + strictRefExpress},
	}
	cases := map[string]map[int]string{}
	for _, c := range strictNotReadCases {
		cases["values_strict_notread_"+c.name+".yaml"] = notReadLines[c.name]
	}
	for _, c := range strictNotFoundCases {
		cases["values_strict_notfound_"+c.name+".yaml"] = notFoundLines[c.name]
	}
	for fixture, lines := range cases {
		t.Run(fixture, func(t *testing.T) {
			want := strictWithLines(t, fixture, lines)
			check(t, fixture, want)
			check(t, strictTwin(t, fixture), strictDoubleIndent(want))
		})
	}
	t.Run("values_strict_read.yaml", func(t *testing.T) {
		check(t, "values_strict_read.yaml", readStrictFixture(t, "expected_values_strict_read.yaml"))
	})
	t.Run("values_strict_claimed_second_key.yaml", func(t *testing.T) {
		check(t, "values_strict_claimed_second_key.yaml", strictWithLines(t, "values_strict_claimed_second_key.yaml", map[int]string{
			5: "    tag: 6.2.4",
			6: "    digest: sha256:7e2c6181ad5c425443b56c7c73a9cd6df24a122345847d1ea9bb86a5afc76325",
		}))
	})
}

// T-4764: strict parse fails when the scanner stopped before the end of the file; a long line under
// the scanner's limit is no failure. The default mode's cut output is today's behaviour, stated and
// not approved.
func TestReplaceTagsStrictFileNotReadToItsEnd(t *testing.T) {
	dir := t.TempDir()
	tooLong := filepath.Join(dir, "values_strict_too_long.yaml")
	if err := os.WriteFile(tooLong, []byte("a: 1\nbig: "+strings.Repeat("x", 70000)+"\nsvc:\n  image: example/unknown:1.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	strictMustFail(t, tooLong, "Parse mode is set to 'strict' and the file could not be read to its end: bufio.Scanner: token too long\n")

	code, stdout, stderr := runReplaceTagsChild(t, "--tagsource", "mafia_tag_source_cdx.json", "--infile", tooLong)
	if code != 0 {
		t.Fatalf("default mode: want exit 0, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if stdout != "a: 1\n" {
		t.Fatalf("default mode: want %q, got %q", "a: 1\n", stdout)
	}

	underLimit := filepath.Join(dir, "values_strict_long_line.yaml")
	head := "a: 1\nbig: " + strings.Repeat("x", 60000) + "\nsvc:\n"
	if err := os.WriteFile(underLimit, []byte(head+"  image: taleodor/mafia-vue:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	strictMustPass(t, underLimit, head+"  image: docker.io/taleodor/mafia-vue:21.08.10@sha256:daa1335d480d9786f9dc1383727ea67b8c141f07ac464cc65afd11db7cff7153\n")
}
