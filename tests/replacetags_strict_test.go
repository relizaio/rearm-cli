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
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// Strict parse of devops replacetags on image blocks: a block header (image: with no value) is
// not judged on its own; a block with a repository: line fails as a whole when it names an image
// the tag source does not list, or one the tag source has no digest for.

const strictChildArgsEnv = "REARM_TEST_REPLACETAGS_STRICT_ARGS"

const strictFailureTail = "cannot find artifact in substitution map: \n\t"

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
