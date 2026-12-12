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
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round (task TPF-384): the inputs that must end in an exit code of
// the command, never in a crash and never in a hang. Each runs the real command in a child of the
// test binary (rig X) with a deadline, so that a crash or a hang is a failed assertion about the
// exit code and the result, not the end of the test binary.

const cgDeadline = 20 * time.Second

// cgChild runs the command with the arguments as a child that runs the test named run.
func cgChild(t *testing.T, run string, args []string, stdin []byte) ciRun {
	t.Helper()
	var childEnv []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "REARM_") && !strings.HasPrefix(kv, "HOME=") {
			childEnv = append(childEnv, kv)
		}
	}
	argv, _ := json.Marshal(args)
	childEnv = append(childEnv, "HOME="+t.TempDir(), ciChildArgs+"="+string(argv))
	ctx, cancel := context.WithTimeout(context.Background(), cgDeadline)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+run+"$")
	child.Env = childEnv
	child.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	code := 0
	err := child.Run()
	if ctx.Err() != nil {
		t.Fatalf("the command did not end within %v", cgDeadline)
	}
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	return ciRun{code, stdout.String(), stderr.String()}
}

// cgCheck runs the input as a rendered file against the list file, in the JSON form, in a child,
// and returns the run and its decoded result when stdout holds one.
func cgCheck(t *testing.T, run, input, list string) (ciRun, ciDoc) {
	t.Helper()
	dir := t.TempDir()
	rendered := filepath.Join(dir, "rendered.yaml")
	if err := os.WriteFile(rendered, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if list == "" {
		list = ciPath("obom.cdx.json")
	}
	r := cgChild(t, run, []string{"devops", "checkimages", "--rendered", rendered, "--tagsource", list, "--format", "json"}, nil)
	var d ciDoc
	if r.stdout != "" {
		d = ciDecode(t, r.stdout)
	}
	return r, d
}

const cgPod = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n  - name: c\n    image: registry.example.com/team/api@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"

func cgWantFailure(t *testing.T, what string, d ciDoc, i int, reason, image string) ciFailure {
	t.Helper()
	if i >= len(d.Failures) {
		t.Fatalf("%s: %d failures, want one at %d", what, len(d.Failures), i)
	}
	f := d.Failures[i]
	if f.Reason != reason || f.Image != image {
		t.Fatalf("%s: failure %d is %s %q, want %s %q", what, i, f.Reason, f.Image, reason, image)
	}
	return f
}

// A field outside any object is judged and counted like any other: a failure without object
// fields, a pattern text counted as not checked (no object means no built-in workload).
func TestCheckImagesFieldsOutsideAnyObject(t *testing.T) {
	ciMaybeChild()
	run := "TestCheckImagesFieldsOutsideAnyObject"
	r, d := cgCheck(t, run, "containers:\n- name: c\n  image: unlisted/x:1\n- name: d\n  image: \"a*b\"\nvolumes:\n- name: v\n  image:\n    reference: unlisted/v:1\n", "")
	if r.code != 3 || r.stderr != "" || d.Images != 2 || d.Failed != 2 || d.PatternsNotChecked != 1 || d.ContainersWithoutImage != 0 {
		t.Fatalf("outside an object: exit %d, stderr %q, %+v", r.code, r.stderr, d)
	}
	f := cgWantFailure(t, "outside an object", d, 0, "NOT_IN_OBOM", "unlisted/x:1")
	if f.ObjectKind != "" || f.ObjectName != "" || f.ObjectNamespace != "" || f.Container != "c" || f.Path != "containers[0]" || f.Document != 1 {
		t.Fatalf("outside an object: %+v", f)
	}
	f = cgWantFailure(t, "a volume outside an object", d, 1, "NOT_IN_OBOM", "unlisted/v:1")
	if f.ObjectKind != "" || f.Container != "v" || f.Path != "volumes[0].image" {
		t.Fatalf("a volume outside an object: %+v", f)
	}
}

// A pattern text in a Pod (apiVersion v1, no group) is an image to judge, a BAD_REFERENCE.
func TestCheckImagesPatternInAPodOfTheCoreGroup(t *testing.T) {
	ciMaybeChild()
	r, d := cgCheck(t, "TestCheckImagesPatternInAPodOfTheCoreGroup", "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\n  namespace: ns\nspec:\n  containers:\n  - name: c\n    image: \"a*b\"\n", "")
	if r.code != 3 || d.Images != 1 || d.Failed != 1 || d.PatternsNotChecked != 0 {
		t.Fatalf("exit %d, %+v", r.code, d)
	}
	f := cgWantFailure(t, "pattern in a pod", d, 0, "BAD_REFERENCE", "a*b")
	if f.ObjectKind != "Pod" || f.ObjectName != "p" || f.ObjectNamespace != "ns" {
		t.Fatalf("%+v", f)
	}
}

// Empty mappings and an image that passes: nothing is wrong with a document that holds {}.
func TestCheckImagesEmptyMappingsAreHarmless(t *testing.T) {
	ciMaybeChild()
	in := "apiVersion: v1\nkind: Pod\nmetadata: {}\nspec:\n  containers:\n  - name: c\n    image: registry.example.com/team/api@" + ciD("a") + "\n    resources: {}\n"
	r, d := cgCheck(t, "TestCheckImagesEmptyMappingsAreHarmless", in, "")
	if r.code != 0 || r.stderr != "" || d.Result != "PASSED" || d.Images != 1 || d.Failed != 0 || d.Documents != 1 {
		t.Fatalf("exit %d, stderr %q, %+v", r.code, r.stderr, d)
	}
	r, d = cgCheck(t, "TestCheckImagesEmptyMappingsAreHarmless", "a: {}\n", "")
	if r.code != 0 || d.Documents != 1 || d.Images != 0 {
		t.Fatalf("a mapping with an empty mapping: exit %d, %+v", r.code, d)
	}
}

// References that end in a slash, in a colon or in an at-sign, and others that are cut short, are
// BAD_REFERENCE, one failure each, and the run ends with exit 3.
func TestCheckImagesCutShortReferencesAreBadReferences(t *testing.T) {
	ciMaybeChild()
	images := []string{"a/", "registry.example.com/", "/", "a//b", "a/:", ":", "@", "a@", "@a", "a/b:", "a/b/", "a:/", "r.io/a/", "x/:t", "//"}
	var in strings.Builder
	in.WriteString("apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n")
	for i, img := range images {
		in.WriteString("  - name: c" + string(rune('a'+i)) + "\n    image: \"" + img + "\"\n")
	}
	r, d := cgCheck(t, "TestCheckImagesCutShortReferencesAreBadReferences", in.String(), "")
	if r.code != 3 || d.Images != len(images) || d.Failed != len(images) {
		t.Fatalf("exit %d, stderr %q, %+v", r.code, r.stderr, d)
	}
	for i, img := range images {
		cgWantFailure(t, img, d, i, "BAD_REFERENCE", img)
	}
}

// A separator line is bare when only blanks and a comment after a blank follow the dashes; every
// other separator line makes the document after it unreadable, and nothing else.
func TestCheckImagesSeparatorsWithComments(t *testing.T) {
	ciMaybeChild()
	run := "TestCheckImagesSeparatorsWithComments"
	bare := cgPod + "--- # a\n" + cgPod + "---\t# b\n" + cgPod + "--- \t# c\n" + cgPod + "---\t \t#\n" + cgPod + "---   \n" + cgPod
	r, d := cgCheck(t, run, bare, "")
	if r.code != 0 || r.stderr != "" || d.Documents != 6 || d.Images != 6 || d.Failed != 0 {
		t.Fatalf("bare separators: exit %d, stderr %q, %+v", r.code, r.stderr, d)
	}
	for _, sep := range []string{"---#c\n", "---x #c\n", "---x#c\n", "---\tx #c\n", "--- x\n", "---- # c\n", "---#\n"} {
		r, d = cgCheck(t, run, cgPod+sep+cgPod, "")
		if r.code != 3 || d.Documents != 2 || d.Images != 1 || d.Failed != 1 || len(d.Failures) != 1 {
			t.Fatalf("separator %q: exit %d, %+v", sep, r.code, d)
		}
		f := cgWantFailure(t, sep, d, 0, "UNREADABLE_DOCUMENT", "")
		if f.Document != 2 {
			t.Fatalf("separator %q: %+v", sep, f)
		}
	}
}

// The purl of a component is read with and without a repository_url.
func TestCheckImagesPurlsOfAList(t *testing.T) {
	ciMaybeChild()
	list := `{"components":[{"type":"container","name":"x","purl":"pkg:docker/team/api@` + ciD("a") + `"},` +
		`{"type":"container","name":"y","purl":"pkg:docker/team/web@` + ciD("b") + `?repository_url=registry.example.com"},` +
		`{"type":"container","name":"z","purl":"pkg:docker/team/z@` + ciD("c") + `?arch=amd64"},` +
		`{"type":"container","name":"w","purl":"pkg:docker/team/w@` + ciD("c") + `?arch=amd64&repository_url=registry.example.com"}]}`
	path := filepath.Join(t.TempDir(), "list.json")
	if err := os.WriteFile(path, []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	in := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n  - name: c\n    image: team/api@" + ciD("a") + "\n  - name: d\n    image: registry.example.com/team/web@" + ciD("b") + "\n"
	r, d := cgCheck(t, "TestCheckImagesPurlsOfAList", in, path)
	if r.code != 0 || r.stderr != "" || d.Result != "PASSED" || d.Images != 2 || d.ObomEntries != 4 || d.ObomEntriesUnusable != 2 {
		t.Fatalf("exit %d, stderr %q, %+v", r.code, r.stderr, d)
	}
}

// Input with and without a final line break, and a lone separator, end with the result.
func TestCheckImagesInputEndsAreHandled(t *testing.T) {
	ciMaybeChild()
	run := "TestCheckImagesInputEndsAreHandled"
	for _, in := range []string{strings.TrimSuffix(cgPod, "\n"), cgPod, cgPod + "---", cgPod + "---\n", "---\n" + cgPod, cgPod + "\n\n\n", strings.ReplaceAll(cgPod, "\n", "\r\n")} {
		r, d := cgCheck(t, run, in, "")
		if r.code != 0 || r.stderr != "" || d.Documents != 1 || d.Images != 1 || d.Failed != 0 {
			t.Fatalf("input %q: exit %d, stderr %q, %+v", in, r.code, r.stderr, d)
		}
	}
	r, _ := cgCheck(t, run, "", "")
	if r.code != 1 || r.stdout != "" || !strings.HasPrefix(r.stderr, "Error: ") {
		t.Fatalf("empty input: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}

// A read that fails half-way is not a pass: the bytes read so far are not the whole input.
type cgBrokenReader struct {
	data []byte
	sent bool
}

func (b *cgBrokenReader) Read(p []byte) (int, error) {
	if b.sent {
		return 0, errors.New("broken pipe, test")
	}
	b.sent = true
	return copy(p, b.data), nil
}

func TestCheckImagesReadErrorIsNotAPass(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmd.RunCheckImages(ciOpts("-", cmd.CheckImagesFormatJSON), &cgBrokenReader{data: []byte(cgPod)}, &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || stderr.String() != "Error: cannot read the rendered manifests: broken pipe, test\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	dir := t.TempDir()
	code = cmd.RunCheckImages(ciOpts(dir, cmd.CheckImagesFormatJSON), strings.NewReader(""), &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || stderr.String() != "Error: cannot read the rendered manifests: read "+dir+": is a directory\n" {
		t.Fatalf("a directory: exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
