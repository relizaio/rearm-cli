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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round (task TPF-384): byte by byte checks of the sets the design
// names (the bytes of a reference, the blanks of a list line and of a separator line, the
// characters of a pattern text), and the cases of the walk that mix objects and plain mappings.
// Every expectation is written out here, not taken from the code under test.

// cbIsReferenceByte is design 3.6, rule 1: A-Z a-z 0-9 . _ - / : @
func cbIsReferenceByte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("._-/:@", c) >= 0
}

// The digest text of a reference is not looked into by any later rule: every byte outside the set
// of rule 1, at any place of it, makes the reference bad, every byte of the set but a second @ is
// fine.
func TestCheckImagesDigestTextHoldsOnlyReferenceBytes(t *testing.T) {
	for b := 0; b < 256; b++ {
		c := byte(b)
		want := cbIsReferenceByte(c) && c != '@'
		for _, s := range []string{"a@d" + string([]byte{c}), "a@" + string([]byte{c}) + "d", "a@" + string([]byte{c})} {
			ref, ok := cmd.ParseImageReference(s)
			if ok != want {
				t.Fatalf("%q: ok %v, want %v", s, ok, want)
			}
			if ok && (ref.Name != "docker.io/library/a" || ref.Digest != s[2:]) {
				t.Fatalf("%q: %+v", s, ref)
			}
		}
	}
	for _, s := range []string{"\u212a.example.com/a", "\u212a/a", "a@\u212a", "reg.io/a:\u212a", "reg.io/\u212aa", "\u0130.example.com/a"} {
		if ref, ok := cmd.ParseImageReference(s); ok {
			t.Fatalf("%q is a reference: %+v", s, ref)
		}
	}
	for _, s := range []string{"a@sha512:ZZZ", "a@sha256:Zz09._-/:", "a@Z", "a@z"} {
		if _, ok := cmd.ParseImageReference(s); !ok {
			t.Fatalf("%q is not a reference", s)
		}
	}
}

// The first part of a name is a registry only when it holds a dot or a colon, or is localhost: any
// other first part is a path part, and an upper-case letter in it makes the reference bad.
func TestCheckImagesFirstPartIsARegistryOnlyByDotColonOrLocalhost(t *testing.T) {
	for c := 'A'; c <= 'Z'; c++ {
		for _, s := range []string{string(c) + "x/a", "x" + string(c) + "/a", string(c) + "/a"} {
			if ref, ok := cmd.ParseImageReference(s); ok {
				t.Fatalf("%q is a reference: %+v", s, ref)
			}
		}
	}
	for _, c := range "abcxyz019_-" {
		s := "a" + string(c) + "x/b"
		ref, ok := cmd.ParseImageReference(s)
		if !ok || ref.Name != "docker.io/"+s {
			t.Fatalf("%q: %+v %v", s, ref, ok)
		}
	}
	for s, name := range map[string]string{"localhost/a": "localhost/a", "localhost:5000/a/b": "localhost:5000/a/b", "a.b/c": "a.b/c", "a:1/c": "a:1/c", "LOCALHOST/a": ""} {
		ref, ok := cmd.ParseImageReference(s)
		if (name != "") != ok || ref.Name != name {
			t.Fatalf("%q: %+v %v", s, ref, ok)
		}
	}
}

// The lines of a text list are trimmed of spaces, tabs and carriage returns and of nothing else.
func TestCheckImagesTextListTrimsOnlyBlanks(t *testing.T) {
	const base = "registry.example.com/team/api"
	var list strings.Builder
	entries, unusable := 0, 0
	for b := 0; b < 256; b++ {
		if b == '\n' {
			continue
		}
		c := string([]byte{byte(b)})
		for _, line := range []string{base + c, c + base} {
			list.WriteString(line + "\n")
			entries++
			_, ok := cmd.ParseImageReference(line)
			if !ok && !strings.ContainsAny(c, " \t\r") {
				unusable++
			}
		}
	}
	path := filepath.Join(t.TempDir(), "list.txt")
	if err := os.WriteFile(path, []byte(list.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := cmd.CheckImagesOptions{Rendered: "-", Format: cmd.CheckImagesFormatJSON, TagSourceFile: path, TagSourceType: "text"}
	r := ciRunWith(opts, []byte(cgPod))
	d := ciDecode(t, r.stdout)
	if d.ObomEntries != entries || d.ObomEntriesUnusable != unusable {
		t.Fatalf("entries %d unusable %d, want %d and %d", d.ObomEntries, d.ObomEntriesUnusable, entries, unusable)
	}
}

// A separator line is bare with blanks only after the dashes; any other byte there makes the
// document after the line unreadable (the hash is in the child tests: it is the one with a rule
// about its place).
func TestCheckImagesSeparatorRestIsBlankOrComment(t *testing.T) {
	for b := 0; b < 256; b++ {
		if b == '\n' || b == '#' {
			continue
		}
		bare := b == ' ' || b == '\t' || b == '\r'
		for _, sep := range []string{"---" + string([]byte{byte(b)}), "--- " + string([]byte{byte(b)})} {
			r := ciStdin(cgPod+sep+"\n"+cgPod, cmd.CheckImagesFormatJSON)
			d := ciDecode(t, r.stdout)
			wantBare := bare
			if wantBare {
				if r.code != 0 || d.Documents != 2 || d.Failed != 0 {
					t.Fatalf("separator %q: exit %d, %+v", sep, r.code, d)
				}
				continue
			}
			if r.code != 3 || d.Documents != 2 || d.Failed != 1 || len(d.Failures) != 1 || d.Failures[0].Reason != "UNREADABLE_DOCUMENT" || d.Failures[0].Document != 2 {
				t.Fatalf("separator %q: exit %d, %+v", sep, r.code, d)
			}
		}
	}
}

// A chunk of one line with one character is a document unless the YAML reader says null for it; a
// comment alone is no document.
func TestCheckImagesLoneCharacterLineIsADocument(t *testing.T) {
	lines := []string{"\v", "\f", "\u0085", "\u00a0", "\u2003", "\u3000", "\v#", "\f x", "\u00a0#"}
	for b := 0x21; b <= 0x7e; b++ {
		lines = append(lines, string([]byte{byte(b)}))
	}
	for _, line := range lines {
		in := line + "\n"
		j, err := yaml.YAMLToJSON([]byte(in))
		isNull := line == "#" || (err == nil && string(j) == "null")
		r := ciStdin(in, cmd.CheckImagesFormatJSON)
		if isNull {
			if r.code != 1 || r.stdout != "" {
				t.Fatalf("%q: exit %d, stdout %q", in, r.code, r.stdout)
			}
			continue
		}
		d := ciDecode(t, r.stdout)
		if (r.code != 0 && r.code != 3) || d.Documents != 1 {
			t.Fatalf("%q: exit %d, %+v", in, r.code, d)
		}
	}
}

// cbWidget is a custom resource holding one container per image text.
func cbWidget(images []string) string {
	var cs []map[string]string
	for i, img := range images {
		cs = append(cs, map[string]string{"name": fmt.Sprintf("n%d", i), "image": img})
	}
	b, _ := json.Marshal(map[string]interface{}{"apiVersion": "example.io/v1", "kind": "Widget", "spec": map[string]interface{}{"containers": cs}})
	return string(b)
}

// In a resource that is no built-in workload a text is a pattern when it holds one of * ? ! | & < >
// and none of { } $, and for no other character.
func TestCheckImagesPatternCharactersAreExactlySeven(t *testing.T) {
	var middle, front []string
	for b := 0x20; b <= 0x7e; b++ {
		middle = append(middle, "a"+string([]byte{byte(b)})+"b")
		front = append(front, "*"+string([]byte{byte(b)}))
	}
	r := ciStdin(cbWidget(middle), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.PatternsNotChecked != 7 || d.Images != 95-7 || d.Failed != 95-7 {
		t.Fatalf("one character in the middle: exit %d, patterns %d, images %d, failed %d", r.code, d.PatternsNotChecked, d.Images, d.Failed)
	}
	r = ciStdin(cbWidget(front), cmd.CheckImagesFormatJSON)
	d = ciDecode(t, r.stdout)
	if r.code != 3 || d.PatternsNotChecked != 95-3 || d.Images != 3 || d.Failed != 3 {
		t.Fatalf("a pattern character and one more: exit %d, patterns %d, images %d, failed %d", r.code, d.PatternsNotChecked, d.Images, d.Failed)
	}
	for _, f := range d.Failures {
		if f.Image != "*{" && f.Image != "*}" && f.Image != "*$" {
			t.Fatalf("a failure for %q", f.Image)
		}
	}
}

// Entries of a container list or of volumes that are no mappings are nothing: they are not
// containers without an image, they are not read at all.
func TestCheckImagesEntriesThatAreNoMappingsAreNotContainers(t *testing.T) {
	a := "registry.example.com/team/api@" + ciD("a")
	in := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n" +
		"  containers: [\"a\", 5, null, [1], {name: m}, {name: n, image: \"" + a + "\"}]\n" +
		"  initContainers: [\"x\", true]\n  ephemeralContainers: [1, \"y\"]\n" +
		"  volumes: [\"v\", 5, null, [2], {name: w}, {name: x, image: \"s\"}, {name: y, image: {}}, {name: z, image: {reference: \"" + a + "\"}}]\n"
	r := ciStdin(in, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 0 || d.Result != "PASSED" || d.Images != 2 || d.ContainersWithoutImage != 2 || d.Failed != 0 || d.PatternsNotChecked != 0 {
		t.Fatalf("exit %d, %+v", r.code, d)
	}
}

// An inner mapping with an apiVersion and no kind (or the other way, or either one that is no text)
// is no object: what is under it belongs to the object above.
func TestCheckImagesInnerMappingWithoutBothTextsIsNoObject(t *testing.T) {
	c := func(name string) string {
		return "    spec:\n      containers:\n      - name: " + name + "\n        image: unlisted/" + name + ":1\n"
	}
	in := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: outer\n  namespace: ns1\nspec:\n" +
		"  one:\n    apiVersion: v1\n" + c("one") +
		"  two:\n    kind: Pod\n" + c("two") +
		"  three:\n    apiVersion: v1\n    kind: 5\n" + c("three") +
		"  four:\n    apiVersion: 5\n    kind: Pod\n" + c("four") +
		"  five:\n    apiVersion: v1\n    kind: Pod\n    metadata:\n      name: inner\n" + c("five")
	r := ciStdin(in, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Images != 5 || d.Failed != 5 {
		t.Fatalf("exit %d, %+v", r.code, d)
	}
	for _, f := range d.Failures {
		if f.Container == "five" {
			if f.ObjectKind != "Pod" || f.ObjectName != "inner" || f.ObjectNamespace != "" {
				t.Fatalf("five: %+v", f)
			}
			continue
		}
		if f.ObjectKind != "Deployment" || f.ObjectName != "outer" || f.ObjectNamespace != "ns1" {
			t.Fatalf("%s: %+v", f.Container, f)
		}
	}
}
