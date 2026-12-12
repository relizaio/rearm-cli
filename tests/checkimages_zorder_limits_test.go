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
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round (task TPF-384): the order of the usage checks and of the
// reads, the stdout writes, and every limit at n-1, n and n+1. Every expectation is written out.

func cmWant(t *testing.T, what string, r ciRun, code int, stdout, stderr string) {
	t.Helper()
	if r.code != code || r.stdout != stdout || r.stderr != stderr {
		t.Fatalf("%s:\nwant exit %d, stdout %q, stderr %q\ngot  exit %d, stdout %q, stderr %q", what, code, stdout, stderr, r.code, r.stdout, r.stderr)
	}
}

const (
	cmErrRendered = "Error: --rendered is required: a file of rendered manifests, or - for standard input"
	cmErrFormat   = "Error: --format must be text or json"
	cmErrMany     = "Error: name one source of the image list: --tagsource, --product, or --instance / --instanceuri"
	cmErrNone     = "Error: no source of the image list: give --tagsource, --product, --instance or --instanceuri, or use an instance or cluster API key"
	cmErrType     = "Error: --type must be cyclonedx or text"
	cmErrProduct  = "Error: --product needs --version or --env, not both"
	cmErrEnv      = "Error: --env and --version need --product"
	cmErrPass     = "Error: --passthrough needs --resultfile: standard output carries the manifests, so the result needs a file"
	cmErrResult   = "Error: --resultfile is used with --passthrough only"
)

// A call with two errors names the first of them, in the order of design 3.3.
func TestCheckImagesUsageErrorOrder(t *testing.T) {
	pass := ciPath("pass.yaml")
	manifests := cmd.CheckImagesStdoutManifests
	for _, c := range []struct {
		name string
		opts cmd.CheckImagesOptions
		line string
	}{
		{"rendered before format", cmd.CheckImagesOptions{Format: "bad", TagSourceFile: "x", TagSourceType: "cyclonedx"}, cmErrRendered},
		{"rendered before everything", cmd.CheckImagesOptions{Format: "text", Product: "p", TagSourceFile: "x", TagSourceType: "xml", Version: "1", Stdout: manifests}, cmErrRendered},
		{"format before the sources", cmd.CheckImagesOptions{Rendered: pass, Format: "bad", Product: "p", TagSourceFile: "x", TagSourceType: "xml"}, cmErrFormat},
		{"an empty format", cmd.CheckImagesOptions{Rendered: pass, Format: "", TagSourceFile: "x", TagSourceType: "cyclonedx"}, cmErrFormat},
		{"a capital in the format", cmd.CheckImagesOptions{Rendered: pass, Format: "Text", TagSourceFile: "x", TagSourceType: "cyclonedx"}, cmErrFormat},
		{"usage before the input is read", cmd.CheckImagesOptions{Rendered: filepath.Join(t.TempDir(), "gone.yaml"), Format: "bad", TagSourceFile: "x", TagSourceType: "cyclonedx"}, cmErrFormat},
		{"two sources before the type", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", Product: "p", TagSourceType: "xml", Version: "1", Environment: "E"}, cmErrMany},
		{"tagsource and instance", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", Instance: "i", TagSourceType: "cyclonedx"}, cmErrMany},
		{"tagsource and instance uri", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", InstanceURI: "u", TagSourceType: "cyclonedx"}, cmErrMany},
		{"product and instance", cmd.CheckImagesOptions{Rendered: pass, Format: "text", Product: "p", Version: "1", Instance: "i", TagSourceType: "cyclonedx"}, cmErrMany},
		{"product and instance uri", cmd.CheckImagesOptions{Rendered: pass, Format: "text", Product: "p", Version: "1", InstanceURI: "u", TagSourceType: "cyclonedx"}, cmErrMany},
		{"no source before the version without a product", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", Version: "1"}, cmErrNone},
		{"no source before the type", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "xml", Stdout: manifests}, cmErrNone},
		{"an other key is no source", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", ApiKeyId: "OTHER__k"}, cmErrNone},
		{"the type before the version", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", TagSourceType: "xml", Version: "1", Stdout: manifests}, cmErrType},
		{"an empty type", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", TagSourceType: ""}, cmErrType},
		{"a capital in the type", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", TagSourceType: "Text"}, cmErrType},
		{"a capital in the other type", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", TagSourceType: "CycloneDX"}, cmErrType},
		{"the product rule before the passthrough rule", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", Product: "p", Version: "1", Environment: "E", Stdout: manifests}, cmErrProduct},
		{"a product with both ways, no result file", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", Product: "p", Version: "1", Environment: "E"}, cmErrProduct},
		{"the version without a product, a tag source", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", TagSourceFile: "x", Version: "1", Stdout: manifests}, cmErrEnv},
		{"the env without a product, a tag source", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", TagSourceFile: "x", Environment: "E", ResultFile: "r"}, cmErrEnv},
		{"the version without a product, an instance", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", Instance: "i", Version: "1"}, cmErrEnv},
		{"the env without a product, an instance uri", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", InstanceURI: "u", Environment: "E"}, cmErrEnv},
		{"the env rule before the passthrough rules", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", TagSourceFile: "x", Version: "1", ResultFile: "r"}, cmErrEnv},
		{"passthrough without a result file", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", TagSourceFile: "x", Stdout: manifests}, cmErrPass},
		{"a result file without passthrough", cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", TagSourceFile: "x", ResultFile: "r"}, cmErrResult},
	} {
		cmWant(t, c.name, ciRunWith(c.opts, nil), 2, "", c.line+"\n")
	}
}

// The rendered input is read and parsed before the list is asked for: a problem of the input is
// named even when the list cannot be read either, and a refused input never reaches the list.
func TestCheckImagesInputIsReadBeforeTheList(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.json")
	for _, c := range []struct {
		name, rendered string
		stdin          []byte
		prefix         string
		exact          bool
	}{
		{"a missing file", filepath.Join(t.TempDir(), "gone.yaml"), nil, "Error: cannot read the rendered manifests: ", false},
		{"over 64 MiB", "-", bytes.Repeat([]byte("#"), 67108865), "Error: the rendered manifests are larger than 67108864 bytes\n", true},
		{"over 10000 documents", "-", []byte(strings.Repeat("a: 1\n---\n", 10000) + "a: 1\n"), "Error: the rendered manifests hold more than 10000 documents\n", true},
	} {
		opts := ciOpts(c.rendered, cmd.CheckImagesFormatJSON)
		opts.TagSourceFile = missing
		r := ciRunWith(opts, c.stdin)
		if r.code != 1 || r.stdout != "" || !strings.HasPrefix(r.stderr, c.prefix) || (c.exact && r.stderr != c.prefix) || strings.Count(r.stderr, "\n") != 1 {
			t.Fatalf("%s: got %d %q %q", c.name, r.code, r.stdout, r.stderr)
		}
	}
}

type cmBrokenWriter struct{ writes int }

func (w *cmBrokenWriter) Write(p []byte) (int, error) {
	w.writes++
	return 0, errors.New("broken pipe")
}

type cmCountingWriter struct {
	buf    bytes.Buffer
	writes int
}

func (w *cmCountingWriter) Write(p []byte) (int, error) {
	w.writes++
	return w.buf.Write(p)
}

// A result that cannot be written is "could not run" (exit 1), not a pass and not a refusal, and
// the result is written in one write.
func TestCheckImagesPlainResultWrite(t *testing.T) {
	for _, c := range []struct{ name, rendered string }{{"a pass", "pass.yaml"}, {"a refusal", "fail.yaml"}} {
		for _, format := range []cmd.CheckImagesFormat{cmd.CheckImagesFormatJSON, cmd.CheckImagesFormatText} {
			broken := &cmBrokenWriter{}
			var stderr bytes.Buffer
			code := cmd.RunCheckImages(ciOpts(ciPath(c.rendered), format), strings.NewReader(""), broken, &stderr)
			if code != 1 || stderr.String() != "Error: cannot write the result: broken pipe\n" || broken.writes != 1 {
				t.Fatalf("%s %s: got %d %q after %d writes", c.name, format, code, stderr.String(), broken.writes)
			}
			counting := &cmCountingWriter{}
			stderr.Reset()
			code = cmd.RunCheckImages(ciOpts(ciPath(c.rendered), format), strings.NewReader(""), counting, &stderr)
			want := ciRunWith(ciOpts(ciPath(c.rendered), format), nil)
			if counting.writes != 1 || counting.buf.String() != want.stdout || code != want.code || stderr.Len() != 0 || want.stdout == "" {
				t.Fatalf("%s %s: %d writes, exit %d, %q", c.name, format, counting.writes, code, counting.buf.String())
			}
		}
	}
	// the manifests of a pass leave in one write, whole
	result := filepath.Join(t.TempDir(), "result.json")
	counting := &cmCountingWriter{}
	var stderr bytes.Buffer
	if code := cmd.RunCheckImages(ciPassthrough("-", result), strings.NewReader(ciP), counting, &stderr); code != 0 || counting.writes != 1 || counting.buf.String() != ciP || stderr.Len() != 0 {
		t.Fatalf("passthrough: exit %d after %d writes, stderr %q", code, counting.writes, stderr.String())
	}
}

// The failed count of the refusal line is the whole count of failures, not the number listed.
func TestCheckImagesPassthroughRefusalLineCountsAllFailures(t *testing.T) {
	var b strings.Builder
	b.WriteString("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: many\nspec:\n  template:\n    spec:\n      containers:\n")
	for i := 0; i < 130; i++ {
		fmt.Fprintf(&b, "      - name: c%d\n        image: unlisted/i%d:1\n", i, i)
	}
	result := filepath.Join(t.TempDir(), "result.json")
	cmWant(t, "130 failures", ciRunWith(ciPassthrough("-", result), []byte(b.String())), 3, "", "Error: the image check failed (failed: 130); no manifest was passed on\n")
	three := ciPod("p", "unlisted/a:1", "unlisted/b:1", "unlisted/c:1")
	result = filepath.Join(t.TempDir(), "result.json")
	cmWant(t, "three failures", ciRunWith(ciPassthrough("-", result), []byte(three)), 3, "", "Error: the image check failed (failed: 3); no manifest was passed on\n")
}

func cmInput(n int) string { return "a: 1\n" + strings.Repeat("#", n-5) }

func cmOneDocumentPassed(input []byte) string {
	return `{"formatVersion":1,"kind":"IMAGE_CHECK","result":"PASSED","listSource":"TAG_SOURCE_FILE",` + ciInputKeys(input) +
		`,"documents":1,"images":0,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":0,"failuresListed":0,"failures":[]}` + "\n"
}

// 64 MiB is the limit: n-1 and n bytes are read from standard input, n+1 is refused from a file.
func TestCheckImagesInputSizeAtTheLimit(t *testing.T) {
	const limit = 67108864
	for _, n := range []int{limit - 1, limit} {
		input := cmInput(n)
		cmWant(t, fmt.Sprintf("stdin of %d bytes", n), ciStdin(input, cmd.CheckImagesFormatJSON), 0, cmOneDocumentPassed([]byte(input)), "")
	}
	file := filepath.Join(t.TempDir(), "over.yaml")
	if err := os.WriteFile(file, []byte(cmInput(limit+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	cmWant(t, "file over the limit", ciRunWith(ciOpts(file, cmd.CheckImagesFormatJSON), nil), 1, "", "Error: the rendered manifests are larger than 67108864 bytes\n")
}

// 10000 counted documents is the limit: n-1 and n pass, n+1 is refused; unreadable documents are
// counted, empty and comment-only ones are not; a chunk after a separator that is not bare is
// counted even when it is empty.
func TestCheckImagesDocumentLimit(t *testing.T) {
	docs := func(n int) string { return strings.Repeat("a: 1\n---\n", n-1) + "a: 1\n" }
	for _, n := range []int{9999, 10000} {
		r := ciStdin(docs(n), cmd.CheckImagesFormatJSON)
		d := ciDecode(t, r.stdout)
		if r.code != 0 || d.Documents != n || d.Failed != 0 {
			t.Fatalf("%d documents: exit %d, %q, %+v", n, r.code, r.stderr, d)
		}
	}
	const tooMany = "Error: the rendered manifests hold more than 10000 documents\n"
	cmWant(t, "10001", ciStdin(docs(10001), cmd.CheckImagesFormatJSON), 1, "", tooMany)
	// 10000 counted documents among any number of separators, empty, comment-only and null chunks
	noise := strings.Repeat("---\n# only a comment\n---\n\n---\nnull\n---\n~\n", 3)
	r := ciStdin(noise+"---\n"+docs(10000)+noise, cmd.CheckImagesFormatJSON)
	if d := ciDecode(t, r.stdout); r.code != 0 || d.Documents != 10000 {
		t.Fatalf("noise: exit %d %q %+v", r.code, r.stderr, d)
	}
	// an unreadable document is counted: 9999 + 1 is the limit, 9999 + 2 is over it
	r = ciStdin(docs(9999)+"---x\nb: 2\n", cmd.CheckImagesFormatJSON)
	if d := ciDecode(t, r.stdout); r.code != 3 || d.Documents != 10000 || d.Failed != 1 || d.Failures[0].Reason != "UNREADABLE_DOCUMENT" || d.Failures[0].Document != 10000 {
		t.Fatalf("9999 + 1 unreadable: exit %d %q %+v", r.code, r.stderr, d)
	}
	cmWant(t, "9999 + 2", ciStdin(docs(9999)+"---x\nb: 2\n---\nc: 3\n", cmd.CheckImagesFormatJSON), 1, "", tooMany)
	cmWant(t, "10000 + 1 unreadable and empty", ciStdin(docs(10000)+"---x\n", cmd.CheckImagesFormatJSON), 1, "", tooMany)
	// a chunk that is empty but follows a separator that is not bare is a counted, unreadable document
	r = ciStdin("a: 1\n---x\n---\n", cmd.CheckImagesFormatText)
	cmWant(t, "an empty chunk after ---x", r, 3, ciL("FAILED", 0, 1, 2, 0)+"\nFAILED UNREADABLE_DOCUMENT document 2\n", "")
}

func cmDeployment(n int) string {
	var b strings.Builder
	b.WriteString("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: many\nspec:\n  template:\n    spec:\n      containers:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "      - name: c%d\n        image: unlisted/i%d:1\n", i, i)
	}
	return b.String()
}

// At most 100 failures are listed: 99 and 100 are all listed with no "more" line, 101 lists 100
// and says that 1 more was not listed; unreadable documents are failures like the rest.
func TestCheckImagesFailureListBoundary(t *testing.T) {
	for _, c := range []struct{ n, listed int }{{99, 99}, {100, 100}, {101, 100}} {
		input := cmDeployment(c.n)
		r := ciStdin(input, cmd.CheckImagesFormatJSON)
		d := ciDecode(t, r.stdout)
		if r.code != 3 || d.Failed != c.n || d.FailuresListed != c.listed || len(d.Failures) != c.listed {
			t.Fatalf("%d failures: exit %d, failed %d, listed %d, %d elements", c.n, r.code, d.Failed, d.FailuresListed, len(d.Failures))
		}
		text := ciStdin(input, cmd.CheckImagesFormatText)
		lines := strings.Split(strings.TrimSuffix(text.stdout, "\n"), "\n")
		wantLines := 1 + c.listed
		if c.n > 100 {
			wantLines++
			if lines[len(lines)-1] != "... and 1 more failures not listed" {
				t.Fatalf("%d failures: last line %q", c.n, lines[len(lines)-1])
			}
		}
		if len(lines) != wantLines || strings.Contains(text.stdout, "more failures") != (c.n > 100) {
			t.Fatalf("%d failures: %d lines, %q", c.n, len(lines), text.stdout[len(text.stdout)-80:])
		}
	}
	input := "a: 1\n" + strings.Repeat("---x\n", 101)
	r := ciStdin(input, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Documents != 102 || d.Failed != 101 || d.FailuresListed != 100 || len(d.Failures) != 100 || d.Failures[99].Document != 101 {
		t.Fatalf("101 unreadable documents: exit %d %+v", r.code, d)
	}
	text := ciStdin(input, cmd.CheckImagesFormatText)
	if !strings.HasSuffix(text.stdout, "FAILED UNREADABLE_DOCUMENT document 101\n... and 1 more failures not listed\n") || strings.Count(text.stdout, "\n") != 102 {
		t.Fatalf("text form of 101 unreadable documents: %d lines, ends %q", strings.Count(text.stdout, "\n"), text.stdout[len(text.stdout)-90:])
	}
}
