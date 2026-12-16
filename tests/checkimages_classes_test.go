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
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round (task TPF-384): the character classes of the strict reference
// parser (design 3.6, rules 5 and 6 and the tag), one class at a time and at the first, the inner
// and the last place, and the forms of a digest. Every expectation is written out here.

const cxRefBytes = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-"

func cxLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 32
	}
	return c
}

func cxIsAlnumLower(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

// A tag starts with a letter, a digit or an underscore, goes on with those and . and -, and holds
// 128 characters at most.
func TestCheckImagesTagClasses(t *testing.T) {
	for i := 0; i < len(cxRefBytes); i++ {
		c := cxRefBytes[i]
		first := c != '.' && c != '-'
		for _, k := range []struct {
			s    string
			want bool
		}{{"r.io/a:" + string(c), first}, {"r.io/a:x" + string(c), true}, {"a:" + string(c) + "x", first}} {
			ref, ok := cmd.ParseImageReference(k.s)
			if ok != k.want {
				t.Fatalf("%q: ok %v, want %v", k.s, ok, k.want)
			}
			if ok && ref.Tag != k.s[strings.Index(k.s, ":")+1:] {
				t.Fatalf("%q: %+v", k.s, ref)
			}
		}
	}
	for n, want := range map[int]bool{1: true, 127: true, 128: true, 129: false, 200: false} {
		s := "r.io/a:" + strings.Repeat("T", n)
		if _, ok := cmd.ParseImageReference(s); ok != want {
			t.Fatalf("a tag of %d: ok %v", n, ok)
		}
	}
	for _, s := range []string{"r.io/a:", "r.io/a:x y", "r.io/a:x:y", "r.io/a:x/y", "a::b"} {
		if _, ok := cmd.ParseImageReference(s); ok {
			t.Fatalf("%q is a reference", s)
		}
	}
}

// A registry is lower-cased, then starts and ends with a letter or a digit, holds letters, digits,
// dots and dashes, and may end in a port of one to five digits.
func TestCheckImagesRegistryClasses(t *testing.T) {
	for i := 0; i < len(cxRefBytes); i++ {
		c := cxRefBytes[i]
		l := cxLower(c)
		cases := []struct {
			s    string
			want bool
		}{
			{string(c) + "x.io/a", cxIsAlnumLower(l)},
			{"x" + string(c) + "x.io/a", cxIsAlnumLower(l) || l == '.' || l == '-'},
			{"x.i" + string(c) + "/a", cxIsAlnumLower(l)},
		}
		for _, k := range cases {
			ref, ok := cmd.ParseImageReference(k.s)
			if ok != k.want {
				t.Fatalf("%q: ok %v, want %v", k.s, ok, k.want)
			}
			if ok && ref.Name != strings.ToLower(k.s) {
				t.Fatalf("%q: %+v", k.s, ref)
			}
		}
	}
	for port, want := range map[string]bool{"0": true, "1": true, "9": true, "12345": true, "99999": true, "00000": true, "123456": false, "": false, "a": false, "9a": false, "-1": false} {
		if _, ok := cmd.ParseImageReference("x.io:" + port + "/a"); ok != want {
			t.Fatalf("port %q: ok %v", port, ok)
		}
	}
	for s, want := range map[string]bool{"ab:1/x": true, "a:1/x": true, "a1:2/x": true, "localhost/x": true, "a.b:5000/x/y": true, "ab:1": true} {
		if _, ok := cmd.ParseImageReference(s); ok != want {
			t.Fatalf("%q: ok %v", s, ok)
		}
	}
}

// A path part is lower-case letters and digits joined by one of ., _, __ or dashes, and it neither
// starts nor ends with a joiner.
func TestCheckImagesPathPartClasses(t *testing.T) {
	for i := 0; i < len(cxRefBytes); i++ {
		c := cxRefBytes[i]
		alnum := cxIsAlnumLower(c)
		cases := []struct {
			s    string
			want bool
		}{
			{"r.io/" + string(c) + "x", alnum},
			{"r.io/a" + string(c) + "x", alnum || c == '.' || c == '_' || c == '-'},
			{"r.io/a" + string(c), alnum},
			{"r.io/a.b" + string(c), alnum},
			{"r.io/a__" + string(c), alnum},
			{"r.io/a--" + string(c), alnum},
			{"r.io/a_" + string(c), alnum},
			{"r.io/a-" + string(c), alnum},
			{"r.io/a." + string(c), alnum},
		}
		for _, k := range cases {
			if _, ok := cmd.ParseImageReference(k.s); ok != k.want {
				t.Fatalf("%q: ok %v, want %v", k.s, ok, k.want)
			}
		}
	}
	for _, joiner := range []string{".", "_", "__", "-", "--", "---", "----"} {
		if _, ok := cmd.ParseImageReference("r.io/ab" + joiner + "cd/e" + joiner + "f"); !ok {
			t.Fatalf("the joiner %q is refused", joiner)
		}
	}
	for _, joiner := range []string{"..", "___", "._", "_.", "-_", "_-", ".-", "-.", "_-_", "__-", "-__", "..."} {
		if _, ok := cmd.ParseImageReference("r.io/ab" + joiner + "cd"); ok {
			t.Fatalf("the joiner %q is accepted", joiner)
		}
	}
	for _, s := range []string{"r.io/a-", "r.io/-a", "r.io/.a", "r.io/a.", "r.io/_a", "r.io/a_", "r.io/a/", "r.io//a", "r.io/a//b", "/a"} {
		if _, ok := cmd.ParseImageReference(s); ok {
			t.Fatalf("%q is a reference", s)
		}
	}
}

// cxDigestReasons judges one Pod container per digest text of the image of the list and returns
// the reasons in order, "" for a pass.
func cxDigestReasons(t *testing.T, digests []string) []string {
	t.Helper()
	var in strings.Builder
	in.WriteString("apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n")
	for i, d := range digests {
		b, _ := json.Marshal("registry.example.com/team/api@" + d)
		in.WriteString("  - name: c" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "\n    image: " + string(b) + "\n")
	}
	r := ciStdin(in.String(), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	reasons := make([]string, len(digests))
	for _, f := range d.Failures {
		for i := range digests {
			if f.Path == "spec.containers["+itoa(i)+"]" {
				reasons[i] = f.Reason
			}
		}
	}
	return reasons
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

// The supported digest is sha256: and 64 lower-case hex digits and nothing else; a form that is
// the right shape of another digest is UNSUPPORTED_DIGEST, a digest of a listed name that is not
// the listed one is a DIGEST_MISMATCH.
func TestCheckImagesDigestForms(t *testing.T) {
	a63 := strings.Repeat("a", 63)
	var digests, want []string
	add := func(d, reason string) { digests, want = append(digests, d), append(want, reason) }
	add(ciD("a"), "")
	add("sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "DIGEST_MISMATCH")
	for _, c := range []string{"0", "9", "a", "f", "/", ":", "@", "`", "[", "{", "!", "+", "~", " ", "g", "G", "A", "F", "Z", "z", "-", "_", ".", "x"} {
		reason := "UNSUPPORTED_DIGEST"
		if strings.Contains("0123456789abcdef", c) {
			reason = "DIGEST_MISMATCH"
		}
		if strings.Contains("@`[{!+~ ", c) {
			reason = "BAD_REFERENCE"
		}
		if c == "a" {
			reason = ""
		}
		add("sha256:"+a63+c, reason)
		add("sha256:"+c+a63, reason)
		add("sha256:"+a63[:30]+c+a63[30:], reason)
	}
	for _, d := range []string{"sha250:", "sha251:", "sha255:", "sha257:", "sha259:", "sha25:", "sha2560:", "sha:", "SHA256:", "Sha256:", "sha256-", "sha256", "sha256::", "sha512:", "md5:", "a:", ":", "sha256: "} {
		reason := "UNSUPPORTED_DIGEST"
		if d == "sha256: " {
			reason = "BAD_REFERENCE"
		}
		add(d+strings.Repeat("a", 64), reason)
	}
	add("sha256:"+strings.Repeat("a", 65), "UNSUPPORTED_DIGEST")
	add("sha256:"+strings.Repeat("a", 1), "UNSUPPORTED_DIGEST")
	add("sha256:", "UNSUPPORTED_DIGEST")
	add("sha256:"+strings.Repeat("a", 128), "UNSUPPORTED_DIGEST")
	add(strings.Repeat("a", 64), "UNSUPPORTED_DIGEST")
	add("sha256:"+strings.ToUpper(strings.Repeat("a", 64)), "UNSUPPORTED_DIGEST")
	got := cxDigestReasons(t, digests)
	for i := range digests {
		if got[i] != want[i] {
			t.Fatalf("digest %q: reason %q, want %q", digests[i], got[i], want[i])
		}
	}
}

// A digest that is in the list under another name is not the digest of this name.
func TestCheckImagesDigestOfAnotherListedNameIsAMismatch(t *testing.T) {
	in := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n" +
		"  - name: one\n    image: registry.example.com/team/api@" + ciD("b") + "\n" +
		"  - name: two\n    image: taleodor/mafia-express@" + ciD("a") + "\n" +
		"  - name: three\n    image: registry.example.com/team/api@" + ciD("a") + "\n"
	r := ciStdin(in, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Images != 3 || d.Failed != 2 || len(d.Failures) != 2 {
		t.Fatalf("exit %d, %+v", r.code, d)
	}
	f := cgWantFailure(t, "api with the digest of mafia-express", d, 0, "DIGEST_MISMATCH", "registry.example.com/team/api@"+ciD("b"))
	if len(f.ObomDigests) != 2 || f.ObomDigests[0] != ciD("a") || f.ObomDigests[1] != ciD("e") || f.Container != "one" {
		t.Fatalf("%+v", f)
	}
	f = cgWantFailure(t, "mafia-express with the digest of api", d, 1, "DIGEST_MISMATCH", "taleodor/mafia-express@"+ciD("a"))
	if len(f.ObomDigests) != 1 || f.ObomDigests[0] != ciD("b") || f.Container != "two" {
		t.Fatalf("%+v", f)
	}
}
