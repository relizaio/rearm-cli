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
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages through the real command, mutation round (task TPF-384): the defaults of the
// flags, the flags that name a source, the help texts the ten list flags share with replacetags,
// and a result file that cannot be written whole. Every expectation is written out.

// Defaults and wiring of the real command: the format is text and the type of the tag source is
// cyclonedx unless a flag says otherwise; --type text and --format json reach the check; a flag of
// the sources, the version or the environment reaches the usage checks; a positional argument is refused.
func TestCheckImagesRealCommandDefaultsAndFlags(t *testing.T) {
	ciMaybeChild()
	run := "TestCheckImagesRealCommandDefaultsAndFlags"
	pass, list := ciPath("pass.yaml"), ciPath("obom.cdx.json")
	ciWant(t, "the default format is text", ciChild(t, run, []string{"devops", "checkimages", "--rendered", pass, "--tagsource", list}, nil), 0, ciL("PASSED", 7, 0, 5, 0)+"\n", "")
	r := ciChild(t, run, []string{"devops", "checkimages", "--rendered", pass, "--tagsource", list, "--format", "json"}, nil)
	if r.code != 0 || !strings.HasPrefix(r.stdout, `{"formatVersion":1,`) || r.stderr != "" {
		t.Fatalf("--format json: %d %q %q", r.code, r.stdout, r.stderr)
	}
	ciWant(t, "a format that is none", ciChild(t, run, []string{"devops", "checkimages", "--rendered", pass, "--tagsource", list, "--format", "xml"}, nil), 2, "", cmErrFormat+"\n")
	textList := filepath.Join(t.TempDir(), "list.txt")
	if err := os.WriteFile(textList, []byte("redis@"+ciD("c")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pod := []byte(ciPod("p", "redis@"+ciD("c")))
	ciWant(t, "--type text", ciChild(t, run, []string{"devops", "checkimages", "--rendered", "-", "--tagsource", textList, "--type", "text"}, pod), 0,
		"Image check PASSED: images 1, failed 0, documents 1, containers without image 0, patterns not checked 0, OBOM entries 1 (unusable 0), list source TAG_SOURCE_FILE\n", "")
	ciWant(t, "the default type is cyclonedx", ciChild(t, run, []string{"devops", "checkimages", "--rendered", "-", "--tagsource", textList}, pod), 1, "",
		"Error: the image list is not a CycloneDX document with a components array\n")
	ciWant(t, "--type xml", ciChild(t, run, []string{"devops", "checkimages", "--rendered", "-", "--tagsource", textList, "--type", "xml"}, pod), 2, "", cmErrType+"\n")
	ciWant(t, "no --rendered", ciChild(t, run, []string{"devops", "checkimages", "--tagsource", list}, nil), 2, "", cmErrRendered+"\n")
	for _, c := range []struct {
		args []string
		line string
	}{
		{[]string{"--tagsource", list, "--version", "1"}, cmErrEnv},
		{[]string{"--tagsource", list, "--env", "PRODUCTION"}, cmErrEnv},
		{[]string{"--tagsource", list, "--product", "shop"}, cmErrMany},
		{[]string{"--tagsource", list, "--instance", "11111111-1111-1111-1111-111111111111"}, cmErrMany},
		{[]string{"--tagsource", list, "--instanceuri", "https://app.example.com/x"}, cmErrMany},
		{[]string{"--product", "shop"}, cmErrProduct},
		{[]string{"--product", "shop", "--version", "1", "--env", "PRODUCTION"}, cmErrProduct},
		{[]string{"--product", "shop", "--version", "1", "--instance", "11111111-1111-1111-1111-111111111111"}, cmErrMany},
		{[]string{"--revision", "3", "--namespace", "shop", "--statetype", "ACTUAL"}, cmErrNone},
		{[]string{"--apikeyid", "OTHER__x", "--apikey", "secret"}, cmErrNone},
		{[]string{"--tagsource", list, "--resultfile", filepath.Join(t.TempDir(), "r.json")}, cmErrResult},
	} {
		ciWant(t, strings.Join(c.args, " "), ciChild(t, run, append([]string{"devops", "checkimages", "--rendered", pass}, c.args...), nil), 2, "", c.line+"\n")
	}
	r = ciChild(t, run, []string{"devops", "checkimages", "--rendered", filepath.Join(t.TempDir(), "gone.yaml"), "--tagsource", list}, nil)
	if r.code != 1 || r.stdout != "" || !strings.HasPrefix(r.stderr, "Error: cannot read the rendered manifests: ") {
		t.Fatalf("a missing file: %d %q %q", r.code, r.stdout, r.stderr)
	}
	r = ciChild(t, run, []string{"devops", "checkimages", "--rendered", pass, "--tagsource", list, "extra"}, nil)
	if r.code != 1 || strings.Contains(r.stdout, "Image check") || !strings.Contains(r.stderr, `Error: unknown command "extra" for "rearm devops checkimages"`) {
		t.Fatalf("a positional argument: %d %q %q", r.code, r.stdout, r.stderr)
	}
}

var cmFlagLine = regexp.MustCompile(`(?m)^\s+(?:-\w, )?--([a-z]+)(?: \w+)?\s{2,}(.*)$`)

func cmFlagTexts(out string) map[string]string {
	flags := map[string]string{}
	for _, m := range cmFlagLine.FindAllStringSubmatch(out, -1) {
		flags[m[1]] = m[2]
	}
	return flags
}

// The ten list flags have the names and the help texts of replacetags; the four own flags are there
// with their texts and defaults.
func TestCheckImagesFlagsAreThoseOfReplaceTags(t *testing.T) {
	ciMaybeChild()
	run := "TestCheckImagesFlagsAreThoseOfReplaceTags"
	mine := ciChild(t, run, []string{"devops", "checkimages", "--help"}, nil)
	theirs := ciChild(t, run, []string{"devops", "replacetags", "--help"}, nil)
	if mine.code != 0 || theirs.code != 0 {
		t.Fatalf("help: %d %d", mine.code, theirs.code)
	}
	a, b := cmFlagTexts(mine.stdout), cmFlagTexts(theirs.stdout)
	for _, name := range []string{"tagsource", "type", "product", "version", "env", "instance", "instanceuri", "revision", "statetype", "namespace"} {
		if a[name] == "" || a[name] != b[name] {
			t.Fatalf("--%s: checkimages says %q, replacetags says %q", name, a[name], b[name])
		}
	}
	for name, text := range map[string]string{
		"rendered":    "File with the rendered manifests, or - for standard input (required)",
		"format":      `Result format: text or json (default "text")`,
		"passthrough": "After a pass, write the manifests to stdout exactly as they were read; needs --resultfile (for a Helm post-renderer)",
		"resultfile":  "With --passthrough: the file the result is written to; it must not exist",
	} {
		if a[name] != text {
			t.Fatalf("--%s: %q, want %q", name, a[name], text)
		}
	}
	for _, line := range []string{
		"Reads rendered Kubernetes manifests (the output of helm template) and checks every image of the",
		"Exit codes: 0 passed; 3 failed (the result names every failing image); 2 a flag of this command is",
		"holds no document, or the input is over 67108864 bytes or 10000 documents).",
	} {
		if !strings.Contains(mine.stdout, line) {
			t.Fatalf("the help does not hold %q", line)
		}
	}
	if !strings.Contains(mine.stdout, "rearm devops checkimages [flags]") {
		t.Fatalf("usage line missing")
	}
	devops := ciChild(t, run, []string{"devops", "--help"}, nil)
	if !regexp.MustCompile(`(?m)^\s+checkimages\s+Check that every container image of rendered manifests is listed by ReARM, by digest$`).MatchString(devops.stdout) {
		t.Fatalf("devops help: %q", devops.stdout)
	}
}

const cmLimitedChild = "REARM_TEST_CHECKIMAGES_FSIZE"

// cmMaybeLimitedChild: in the child, lower the file size limit of the process (a write past it fails
// instead of killing the process) and run the real command.
func cmMaybeLimitedChild() {
	limit := os.Getenv(cmLimitedChild)
	if limit == "" {
		return
	}
	var argv []string
	if err := json.Unmarshal([]byte(os.Getenv(ciChildArgs)), &argv); err != nil {
		os.Exit(99)
	}
	signal.Ignore(syscall.SIGXFSZ)
	var n uint64
	for _, c := range limit {
		n = n*10 + uint64(c-'0')
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: n, Max: n}); err != nil {
		os.Exit(98)
	}
	os.Args = append([]string{"rearm"}, argv...)
	cmd.Execute()
	os.Exit(0)
}

// A result file that was created and could not be written whole is removed: no half-written result
// is left to be taken for a verdict, nothing of the manifests leaves, and the exit code is 1.
func TestCheckImagesResultFileThatCannotBeWrittenWholeIsRemoved(t *testing.T) {
	cmMaybeLimitedChild()
	dir := t.TempDir()
	result := filepath.Join(dir, "result.json")
	argv, _ := json.Marshal([]string{"devops", "checkimages", "--rendered", "-", "--tagsource", ciPath("obom.cdx.json"), "--format", "json", "--passthrough", "--resultfile", result})
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "REARM_") && !strings.HasPrefix(kv, "HOME=") {
			env = append(env, kv)
		}
	}
	child := exec.Command(os.Args[0], "-test.run=^TestCheckImagesResultFileThatCannotBeWrittenWholeIsRemoved$")
	child.Env = append(env, "HOME="+t.TempDir(), ciChildArgs+"="+string(argv), cmLimitedChild+"=100")
	child.Stdin = strings.NewReader(ciP)
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	err := child.Run()
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != 1 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "Error: cannot write the result file: ") || strings.Count(stderr.String(), "\n") != 1 {
		t.Fatalf("got %v, stdout %q, stderr %q", err, stdout.String(), stderr.String())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("the half-written result file is left: %v", entries)
	}
}
