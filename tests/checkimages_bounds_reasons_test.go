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
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round (task TPF-384): the bound of every printed text at n-1, n and
// n+1, the digests of the list shown with a failure, the digest forms, and the order of the reasons
// when two of them apply. Every expectation is written out.

func cmCut(s string, max int) string {
	if len(s) > max {
		return s[:max] + "..."
	}
	return s
}

// cmWidget is a custom object whose fields are the texts under test; its one container has an
// image the list does not hold, so it fails once.
func cmWidget(kind, namespace, name, container, key, image string) string {
	return "apiVersion: example.com/v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n  namespace: " + namespace + "\n" +
		key + ":\n  containers:\n  - name: " + container + "\n    image: " + image + "\n"
}

// Every text that comes from the input is cut at its own bound: 256 bytes for the image, 200 for the
// path, 100 for the kind, the namespace, the object name and the container; a text of exactly the
// bound is whole, one byte more is cut and ends in three dots.
func TestCheckImagesEveryFieldIsBoundedAtItsOwnLimit(t *testing.T) {
	rep := func(n int) string { return strings.Repeat("x", n) }
	q := func(s string) string { return fmt.Sprintf("%q", s) }
	for _, f := range []struct {
		name  string
		max   int
		build func(n int) string
		got   func(f ciFailure) string
		want  func(n int) string
		token func(text string) string // the text form around the text
	}{
		{"objectKind", 100, func(n int) string { return cmWidget(rep(n), "ns", "w", "c", "spec", "unlisted/x:1") }, func(f ciFailure) string { return f.ObjectKind }, rep,
			func(s string) string { return "at " + s + ` "w" namespace "ns"` }},
		{"objectNamespace", 100, func(n int) string { return cmWidget("W", rep(n), "w", "c", "spec", "unlisted/x:1") }, func(f ciFailure) string { return f.ObjectNamespace }, rep,
			func(s string) string { return `at W "w" namespace ` + q(s) + ` container "c"` }},
		{"objectName", 100, func(n int) string { return cmWidget("W", "ns", rep(n), "c", "spec", "unlisted/x:1") }, func(f ciFailure) string { return f.ObjectName }, rep,
			func(s string) string { return "at W " + q(s) + ` namespace "ns"` }},
		{"container", 100, func(n int) string { return cmWidget("W", "ns", "w", rep(n), "spec", "unlisted/x:1") }, func(f ciFailure) string { return f.Container }, rep,
			func(s string) string { return `namespace "ns" container ` + q(s) + " (document 1" }},
		{"path", 200, func(n int) string { return cmWidget("W", "ns", "w", "c", rep(n-14), "unlisted/x:1") }, func(f ciFailure) string { return f.Path },
			func(n int) string { return rep(n-14) + ".containers[0]" }, func(s string) string { return "(document 1, " + s + ")\n" }},
		{"image", 256, func(n int) string { return cmWidget("W", "ns", "w", "c", "spec", "unlisted/"+rep(n-9)) }, func(f ciFailure) string { return f.Image },
			func(n int) string { return "unlisted/" + rep(n-9) }, func(s string) string { return "image " + q(s) + " at W" }},
	} {
		for _, n := range []int{f.max - 1, f.max, f.max + 1, f.max + 60} {
			want := cmCut(f.want(n), f.max)
			cut := n > f.max
			text := ciStdin(f.build(n), cmd.CheckImagesFormatText)
			if text.code != 3 || !strings.Contains(text.stdout, f.token(want)) {
				t.Fatalf("%s %d (text): exit %d, %q", f.name, n, text.code, text.stdout)
			}
			if got := strings.Count(text.stdout, "..."); got != map[bool]int{true: 1, false: 0}[cut] {
				t.Fatalf("%s %d (text): %d times three dots in %q", f.name, n, got, text.stdout)
			}
			r := ciStdin(f.build(n), cmd.CheckImagesFormatJSON)
			d := ciDecode(t, r.stdout)
			if r.code != 3 || len(d.Failures) != 1 || f.got(d.Failures[0]) != want {
				t.Fatalf("%s %d: want %q, got %+v", f.name, n, want, d.Failures)
			}
			if cut != strings.HasSuffix(f.got(d.Failures[0]), "...") || len(f.got(d.Failures[0])) != len(want) {
				t.Fatalf("%s %d: length %d", f.name, n, len(f.got(d.Failures[0])))
			}
		}
	}
}

// Every byte outside 0x20-0x7E becomes one ?, in every printed text; 0x1f and 0x7f are outside, 0x20
// and 0x7e are inside, a character of two bytes gives two; a cut that falls inside a character
// leaves one ? for the byte kept.
func TestCheckImagesUnprintableBytesBecomeQuestionMarks(t *testing.T) {
	odd := "a\x1fb c~d\x7fe\u0080f"
	want := "a?b c~d?e??f"
	input := "apiVersion: example.com/v1\nkind: " + fmt.Sprintf("%q", odd) + "\nmetadata:\n  name: " + fmt.Sprintf("%q", odd) + "\n  namespace: " + fmt.Sprintf("%q", odd) + "\n" +
		fmt.Sprintf("%q", odd) + ":\n  containers:\n  - name: " + fmt.Sprintf("%q", odd) + "\n    image: " + fmt.Sprintf("%q", odd) + "\n"
	r := ciStdin(input, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || len(d.Failures) != 1 {
		t.Fatalf("exit %d %+v", r.code, d)
	}
	f := d.Failures[0]
	if f.Image != want || f.ObjectKind != want || f.ObjectName != want || f.ObjectNamespace != want || f.Container != want || f.Path != want+".containers[0]" || f.Reason != "BAD_REFERENCE" {
		t.Fatalf("got %+v", f)
	}
	// 98 bytes and a character of two bytes make exactly 100 bytes: not cut; one byte more is cut inside the character
	name := func(text string) string {
		return "apiVersion: example.com/v1\nkind: W\nmetadata:\n  name: " + fmt.Sprintf("%q", text) + "\nspec:\n  containers:\n  - name: c\n    image: unlisted/x:1\n"
	}
	whole := strings.Repeat("n", 98) + "\u00e9"
	r = ciStdin(name(whole), cmd.CheckImagesFormatJSON)
	if got := ciDecode(t, r.stdout).Failures[0].ObjectName; got != strings.Repeat("n", 98)+"??" {
		t.Fatalf("100 bytes: %q", got)
	}
	r = ciStdin(name(whole+"tail"), cmd.CheckImagesFormatJSON)
	if got := ciDecode(t, r.stdout).Failures[0].ObjectName; got != strings.Repeat("n", 98)+"??..." {
		t.Fatalf("a cut after the character: %q", got)
	}
	r = ciStdin(name(strings.Repeat("n", 99)+"\u00e9tail"), cmd.CheckImagesFormatJSON)
	if got := ciDecode(t, r.stdout).Failures[0].ObjectName; got != strings.Repeat("n", 99)+"?..." {
		t.Fatalf("a cut inside the character: %q", got)
	}
}

func cmManyList(t *testing.T, digests ...string) string {
	t.Helper()
	var b strings.Builder
	for _, d := range digests {
		b.WriteString("registry.example.com/team/many@" + ciD(d) + "\n")
	}
	list := filepath.Join(t.TempDir(), "list.txt")
	if err := os.WriteFile(list, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return list
}

// The digests the list holds for a name are shown with the three reasons that need them: sorted,
// each once, at most five (4 and 5 whole, 6 and 7 cut); the text form joins them with a comma and a
// blank. The other reasons show none.
func TestCheckImagesListedDigestsShownSortedAndAtMostFive(t *testing.T) {
	many := "registry.example.com/team/many"
	images := []string{many + ":1", many + "@sha512:" + strings.Repeat("f", 128), many + "@" + ciD("0")}
	reasons := []string{"NO_DIGEST_IN_REFERENCE", "UNSUPPORTED_DIGEST", "DIGEST_MISMATCH"}
	for _, c := range []struct {
		listed []string
		shown  []string
	}{
		{[]string{"f", "1", "b", "3"}, []string{"1", "3", "b", "f"}},
		{[]string{"f", "1", "b", "3", "e"}, []string{"1", "3", "b", "e", "f"}},
		{[]string{"f", "1", "b", "3", "e", "2"}, []string{"1", "2", "3", "b", "e"}},
		{[]string{"f", "1", "b", "3", "e", "2", "9"}, []string{"1", "2", "3", "9", "b"}},
		{[]string{"f", "1", "f", "1", "b"}, []string{"1", "b", "f"}},
	} {
		opts := ciOpts("-", cmd.CheckImagesFormatJSON)
		opts.TagSourceFile, opts.TagSourceType = cmManyList(t, c.listed...), "text"
		want := make([]string, len(c.shown))
		for i, s := range c.shown {
			want[i] = ciD(s)
		}
		r := ciRunWith(opts, []byte(ciPod("p", images...)))
		d := ciDecode(t, r.stdout)
		if r.code != 3 || len(d.Failures) != 3 {
			t.Fatalf("%v: exit %d %+v", c.listed, r.code, d)
		}
		for i, f := range d.Failures {
			if f.Reason != reasons[i] || !reflect.DeepEqual(f.ObomDigests, want) {
				t.Fatalf("%v: failure %d: %+v, want %s with %v", c.listed, i, f, reasons[i], want)
			}
		}
		opts.Format = cmd.CheckImagesFormatText
		r = ciRunWith(opts, []byte(ciPod("p", images...)))
		if !strings.HasSuffix(strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")[1], `; OBOM digests: `+strings.Join(want, ", ")) {
			t.Fatalf("%v: text form %q", c.listed, r.stdout)
		}
	}
	// no digest is shown when the reason is another one
	opts := ciOpts("-", cmd.CheckImagesFormatText)
	opts.TagSourceFile, opts.TagSourceType = cmManyList(t, "a", "b"), "text"
	r := ciRunWith(opts, []byte(ciPod("p", "unlisted/x@"+ciD("a"), "{{ .Values.image }}")))
	if strings.Contains(r.stdout, "OBOM digests") {
		t.Fatalf("digests shown for NOT_IN_OBOM or BAD_REFERENCE: %q", r.stdout)
	}
}

// Only sha256: and 64 lower-case hexadecimal characters is a digest, in a rendered image and in the
// list, whatever the way the list gives it.
func TestCheckImagesDigestFormsInTheImageAndInTheList(t *testing.T) {
	a := strings.Repeat("a", 64)
	api := "registry.example.com/team/api@"
	bad := []string{"sha256:" + a[:63], "sha256:" + a + "a", "SHA256:" + a, "sha256:" + strings.ToUpper(a), "sha256:" + strings.Repeat("A", 32) + strings.Repeat("a", 32),
		"sha256:" + a[:63] + "g", "sha256" + a, "sha256-" + a, "sha256:", "sha256:" + a + ":x", "sha512:" + a, "x" + a}
	var images []string
	for _, d := range bad {
		images = append(images, api+d)
	}
	r := ciStdin(ciPod("p", images...), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || len(d.Failures) != len(bad) {
		t.Fatalf("exit %d, %d failures", r.code, len(d.Failures))
	}
	for i, f := range d.Failures {
		if f.Reason != "UNSUPPORTED_DIGEST" || f.Image != images[i] || !reflect.DeepEqual(f.ObomDigests, []string{ciD("a"), ciD("e")}) {
			t.Fatalf("image %d: %+v", i, f)
		}
	}
	// the list: a name whose only digests are of another form has no digest
	var list strings.Builder
	var want []string
	for i, dg := range bad {
		fmt.Fprintf(&list, "registry.example.com/team/n%d@%s\n", i, dg)
		want = append(want, fmt.Sprintf("registry.example.com/team/n%d@%s", i, ciD("a")))
	}
	list.WriteString("registry.example.com/team/good@" + ciD("a") + "\n")
	file := filepath.Join(t.TempDir(), "list.txt")
	if err := os.WriteFile(file, []byte(list.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.TagSourceFile, opts.TagSourceType = file, "text"
	r = ciRunWith(opts, []byte(ciPod("p", append(want, "registry.example.com/team/good@"+ciD("a"))...)))
	d = ciDecode(t, r.stdout)
	if r.code != 3 || d.Images != len(bad)+1 || d.Failed != len(bad) || d.ObomEntries != len(bad)+1 || d.ObomEntriesUnusable != 0 {
		t.Fatalf("text list: exit %d %+v", r.code, d)
	}
	for i, f := range d.Failures {
		if f.Reason != "OBOM_HAS_NO_DIGEST" || f.Image != want[i] || len(f.ObomDigests) != 0 {
			t.Fatalf("text list, image %d: %+v", i, f)
		}
	}
	// the CycloneDX hash content in the same forms
	var comps []string
	for i, dg := range []string{a[:63], a + "a", strings.ToUpper(a), a[:63] + "g", "sha256:" + a, ""} {
		comps = append(comps, fmt.Sprintf(`{"type":"container","name":"registry.example.com/team/n%d","hashes":[{"alg":"SHA-256","content":"%s"}]}`, i, dg))
	}
	comps = append(comps, `{"type":"container","name":"registry.example.com/team/good","hashes":[{"alg":"SHA-256","content":"`+a+`"}]}`)
	file = filepath.Join(t.TempDir(), "list.json")
	if err := os.WriteFile(file, []byte(`{"components":[`+strings.Join(comps, ",")+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.TagSourceFile, opts.TagSourceType = file, "cyclonedx"
	r = ciRunWith(opts, []byte(ciPod("p", want[:6]...)+"---\n"+ciPod("q", "registry.example.com/team/good@"+ciD("a"))))
	d = ciDecode(t, r.stdout)
	if r.code != 3 || d.Images != 7 || d.Failed != 6 || d.ObomEntries != 7 {
		t.Fatalf("cyclonedx list: exit %d %+v", r.code, d)
	}
	for i, f := range d.Failures {
		if f.Reason != "OBOM_HAS_NO_DIGEST" || f.Image != want[i] {
			t.Fatalf("cyclonedx list, image %d: %+v", i, f)
		}
	}
}

// When two reasons apply the first of design 3.7 is the one named.
func TestCheckImagesReasonOrderWhenTwoApply(t *testing.T) {
	sha512 := "@sha512:" + strings.Repeat("f", 128)
	nodigest := "registry.example.com/team/nodigest"
	api := "registry.example.com/team/api"
	images := []struct{ image, reason string }{
		{nodigest + ":0.1", "NO_DIGEST_IN_REFERENCE"},     // the list has no digest either: reason 3 before 5
		{nodigest + sha512, "UNSUPPORTED_DIGEST"},         // reason 4 before 5
		{nodigest + "@" + ciD("a"), "OBOM_HAS_NO_DIGEST"}, // reason 5
		{"unlisted/x", "NOT_IN_OBOM"},                     // reason 2 before 3
		{"unlisted/x" + sha512, "NOT_IN_OBOM"},            // reason 2 before 4
		{"unlisted/x@" + ciD("a"), "NOT_IN_OBOM"},         // reason 2 before 6
		{api + ":1:2@" + ciD("a"), "BAD_REFERENCE"},       // reason 1 before everything
		{"registry.example.com/team/Api@" + ciD("a"), "BAD_REFERENCE"},
		{"unlisted/x:1:2", "BAD_REFERENCE"},              // reason 1 before 2
		{api + sha512 + ":latest", "UNSUPPORTED_DIGEST"}, // reason 4 before 6
		{api + ":1.4.0@" + ciD("f"), "DIGEST_MISMATCH"},  // reason 6
		{api + ":1.4.0@" + ciD("e"), ""},                 // passes
	}
	var in []string
	for _, c := range images {
		in = append(in, c.image)
	}
	r := ciStdin(ciPod("p", in...), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Images != len(images) || d.Failed != len(images)-1 {
		t.Fatalf("exit %d %+v", r.code, d)
	}
	for i, f := range d.Failures {
		if f.Reason != images[i].reason || f.Image != images[i].image || f.Path != fmt.Sprintf("spec.containers[%d]", i) {
			t.Fatalf("image %d: want %s for %s, got %+v", i, images[i].reason, images[i].image, f)
		}
	}
	if d.Failures[0].ObomDigests == nil || len(d.Failures[0].ObomDigests) != 0 || len(d.Failures[1].ObomDigests) != 0 {
		t.Fatalf("the list holds no digest for that name: %+v %+v", d.Failures[0], d.Failures[1])
	}
}
