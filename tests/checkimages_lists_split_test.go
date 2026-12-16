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
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round (task TPF-384): the separators of the stream, the empty and
// comment-only chunks, the lists as the design 3.5 reads them, and ParseImageReference at its edges.
// Every expectation is written out.

// The rest of a separator line decides whether it is bare: only spaces, tabs and a carriage return,
// then optionally a # comment that follows a space or a tab. After a bare one the next document is
// read; after any other the next document is unreadable, whatever it holds.
func TestCheckImagesSeparatorForms(t *testing.T) {
	cm := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"
	pod := ciPod("p", "unlisted/x:1")
	for _, c := range []struct {
		sep  string
		bare bool
	}{
		{"---", true}, {"--- ", true}, {"---\t", true}, {"--- \t ", true}, {"---\r", true}, {"--- \r", true}, {"--- #", true}, {"--- # c", true}, {"---\t#c", true},
		{"--- \t# c # more", true}, {"---   #   ", true}, {"--- ##", true}, {"--- #\r", true},
		{"---x", false}, {"--- x", false}, {"--- |", false}, {"--- >", false}, {"---#c", false}, {"---a#c", false}, {"--- x # c", false}, {"----", false},
		{"--- -", false}, {"--- !!str", false}, {"--- &a", false}, {"--- {}", false}, {"--- a: 1", false}, {"---\v", false}, {"---\f", false}, {"--- \u00a0", false},
		{"--- # c\x01", true},
	} {
		r := ciStdin(cm+c.sep+"\n"+pod, cmd.CheckImagesFormatJSON)
		d := ciDecode(t, r.stdout)
		if c.bare {
			if r.code != 3 || d.Documents != 2 || d.Images != 1 || len(d.Failures) != 1 || d.Failures[0].Reason != "NOT_IN_OBOM" || d.Failures[0].Document != 2 {
				t.Fatalf("%q: a bare separator, got exit %d %+v", c.sep, r.code, d)
			}
		} else if r.code != 3 || d.Documents != 2 || d.Images != 0 || len(d.Failures) != 1 || d.Failures[0].Reason != "UNREADABLE_DOCUMENT" || d.Failures[0].Document != 2 {
			t.Fatalf("%q: not a bare separator, got exit %d %+v", c.sep, r.code, d)
		}
	}
	// only the document after the line is unreadable; the one after the next bare separator is read
	r := ciStdin(cm+"---x\n"+pod+"---\n"+pod, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Documents != 3 || d.Images != 1 || len(d.Failures) != 2 || d.Failures[0].Reason != "UNREADABLE_DOCUMENT" || d.Failures[0].Document != 2 ||
		d.Failures[1].Reason != "NOT_IN_OBOM" || d.Failures[1].Document != 3 {
		t.Fatalf("a bad separator and a good one: exit %d %+v", r.code, d)
	}
	// a separator that is the last line without a line break
	cmWant(t, "---x at the end", ciStdin("a: 1\n---x", cmd.CheckImagesFormatText), 3, ciL("FAILED", 0, 1, 2, 0)+"\nFAILED UNREADABLE_DOCUMENT document 2\n", "")
	cmWant(t, "--- at the end", ciStdin("a: 1\n---", cmd.CheckImagesFormatText), 0, ciL("PASSED", 0, 0, 1, 0)+"\n", "")
	// a separator at the start of the input
	cmWant(t, "--- at the start", ciStdin("---\na: 1\n", cmd.CheckImagesFormatText), 0, ciL("PASSED", 0, 0, 1, 0)+"\n", "")
	cmWant(t, "---x at the start", ciStdin("---x\na: 1\n", cmd.CheckImagesFormatText), 3, ciL("FAILED", 0, 1, 1, 0)+"\nFAILED UNREADABLE_DOCUMENT document 1\n", "")
	// only a line that begins with the three dashes is a separator
	indented := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\ndata:\n  k: |\n    ---\n    containers:\n    - image: evil/not-read:1\n  ---x: y\n"
	cmWant(t, "an indented ---", ciStdin(indented, cmd.CheckImagesFormatText), 0, ciL("PASSED", 0, 0, 1, 0)+"\n", "")
}

// A chunk that is blank or holds only comments, whatever its blanks are, is not a document.
func TestCheckImagesBlankChunksAreNotDocuments(t *testing.T) {
	for _, input := range []string{"---\n\t# c\n---\n \t\r\n", "\r\n\r\n", " \t \n\t\n", "\t# only a tab and a comment\n", "# one\r\n# two\r\n---\r\n\r\n", "  # indented comment\n---\n"} {
		for _, format := range []cmd.CheckImagesFormat{cmd.CheckImagesFormatJSON, cmd.CheckImagesFormatText} {
			cmWant(t, fmt.Sprintf("%q", input), ciStdin(input, format), 1, "", ciNoDocument)
		}
	}
	// a document that follows blank chunks is number 1, and one with a comment after its content is read
	cmWant(t, "numbers", ciStdin("# c\n---\n\t# d\n---\nhello # x\n", cmd.CheckImagesFormatText), 3, ciL("FAILED", 0, 1, 1, 0)+"\nFAILED UNREADABLE_DOCUMENT document 1\n", "")
}

func cmList(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// cmCycloneDx is a list of container components, each written out; the images are in one Pod.
func cmCheckList(t *testing.T, components string, images ...string) (ciRun, ciDoc) {
	t.Helper()
	opts := ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.TagSourceFile = cmList(t, "list.json", `{"components":[`+components+`]}`)
	r := ciRunWith(opts, []byte(ciPod("p", images...)))
	return r, ciDecode(t, r.stdout)
}

// The entries of a CycloneDX list as design 3.5 reads them, one rule at a time.
func TestCheckImagesCycloneDxEntryRules(t *testing.T) {
	a, e, c := ciD("a"), ciD("e"), ciD("c")
	hash := func(alg, content string) string { return fmt.Sprintf(`{"alg":%q,"content":%q}`, alg, content) }
	comp := func(name string, hashes ...string) string {
		return fmt.Sprintf(`{"type":"container","name":%q,"hashes":[%s]}`, name, strings.Join(hashes, ","))
	}
	const n = "registry.example.com/team/x"
	for _, tc := range []struct {
		name       string
		components string
		image      string
		reason     string // empty: passes
		digests    []string
		entries    int
		unusable   int
	}{
		{"the first SHA-256 hash is the digest", comp(n, hash("SHA-256", strings.Repeat("a", 64)), hash("SHA-256", strings.Repeat("e", 64))), n + "@" + a, "", nil, 1, 0},
		{"the second SHA-256 hash is not", comp(n, hash("SHA-256", strings.Repeat("a", 64)), hash("SHA-256", strings.Repeat("e", 64))), n + "@" + e, "DIGEST_MISMATCH", []string{a}, 1, 0},
		{"an algorithm other than the exact name", comp(n, hash("sha-256", strings.Repeat("a", 64))), n + "@" + a, "OBOM_HAS_NO_DIGEST", nil, 1, 0},
		{"a hash that is not a mapping is skipped", `{"type":"container","name":"` + n + `","hashes":["x",5,null,` + hash("SHA-256", strings.Repeat("a", 64)) + `]}`, n + "@" + a, "", nil, 1, 0},
		{"hashes that are no list", `{"type":"container","name":"` + n + `","hashes":` + hash("SHA-256", strings.Repeat("a", 64)) + `}`, n + "@" + a, "OBOM_HAS_NO_DIGEST", nil, 1, 0},
		{"a content that is no text", `{"type":"container","name":"` + n + `","hashes":[{"alg":"SHA-256","content":5}]}`, n + "@" + a, "OBOM_HAS_NO_DIGEST", nil, 1, 0},
		{"no content", `{"type":"container","name":"` + n + `","hashes":[{"alg":"SHA-256"}]}`, n + "@" + a, "OBOM_HAS_NO_DIGEST", nil, 1, 0},
		{"the hash is the digest, not the name's", comp(n+"@"+a, hash("SHA-256", strings.Repeat("e", 64))), n + "@" + e, "", nil, 1, 0},
		{"the name's digest is dropped when a hash is there", comp(n+"@"+a, hash("SHA-256", strings.Repeat("e", 64))), n + "@" + a, "DIGEST_MISMATCH", []string{e}, 1, 0},
		{"an unusable hash leaves no digest, not the name's", comp(n+"@"+a, hash("SHA-256", strings.Repeat("E", 64))), n + "@" + a, "OBOM_HAS_NO_DIGEST", nil, 1, 0},
		{"another algorithm leaves the name's digest", comp(n+"@"+a, hash("SHA-512", strings.Repeat("e", 128))), n + "@" + a, "", nil, 1, 0},
		{"a purl, with its repository", `{"type":"container","name":"x","purl":"pkg:docker/team/x@` + a + `?repository_url=registry.example.com"}`, n + "@" + a, "", nil, 1, 0},
		{"a purl is read, the hashes are not", `{"type":"container","name":"x","purl":"pkg:docker/team/x@` + a + `?repository_url=registry.example.com","hashes":[` + hash("SHA-256", strings.Repeat("e", 64)) + `]}`, n + "@" + e, "DIGEST_MISMATCH", []string{a}, 1, 0},
		{"a purl without a repository", `{"type":"container","name":"x","purl":"pkg:docker/library/redis@` + c + `"}`, "redis@" + c, "", nil, 1, 0},
		{"a purl of another scheme is unusable", `{"type":"container","name":"` + n + `","purl":"pkg:oci/team/x@` + a + `?repository_url=registry.example.com"}`, n + "@" + a, "NOT_IN_OBOM", nil, 1, 1},
		{"an empty purl is a text and unusable", `{"type":"container","name":"` + n + `","purl":"","hashes":[` + hash("SHA-256", strings.Repeat("a", 64)) + `]}`, n + "@" + a, "NOT_IN_OBOM", nil, 1, 1},
		{"a purl that is no text leaves the name", `{"type":"container","name":"` + n + `","purl":5,"hashes":[` + hash("SHA-256", strings.Repeat("a", 64)) + `]}`, n + "@" + a, "", nil, 1, 0},
		{"another type is no entry", `{"type":"Container","name":"` + n + `"},{"name":"` + n + `"},{"type":5,"name":"` + n + `"},{"type":"library","name":"` + n + `"}`, n + "@" + a, "NOT_IN_OBOM", nil, 0, 0},
		{"elements that are no mapping are skipped", `"text",5,null,[1],true,` + comp(n, hash("SHA-256", strings.Repeat("a", 64))), n + "@" + a, "", nil, 1, 0},
		{"a container without a name is unusable", `{"type":"container"},{"type":"container","name":5},{"type":"container","name":""}`, n + "@" + a, "NOT_IN_OBOM", nil, 3, 3},
		{"two entries of one name", comp(n, hash("SHA-256", strings.Repeat("a", 64))) + "," + comp(n+":2", hash("SHA-256", strings.Repeat("e", 64))), n + "@" + e, "", nil, 2, 0},
	} {
		r, d := cmCheckList(t, tc.components, tc.image)
		if tc.reason == "" {
			if r.code != 0 || d.Failed != 0 || d.ObomEntries != tc.entries || d.ObomEntriesUnusable != tc.unusable {
				t.Fatalf("%s: want a pass, got exit %d %+v", tc.name, r.code, d)
			}
			continue
		}
		if r.code != 3 || len(d.Failures) != 1 || d.Failures[0].Reason != tc.reason || d.ObomEntries != tc.entries || d.ObomEntriesUnusable != tc.unusable ||
			strings.Join(d.Failures[0].ObomDigests, ",") != strings.Join(tc.digests, ",") {
			t.Fatalf("%s: want %s with %v, got exit %d %+v", tc.name, tc.reason, tc.digests, r.code, d)
		}
	}
}

// A list that is not a CycloneDX document with a components array is no list: could not run.
func TestCheckImagesListThatIsNoCycloneDx(t *testing.T) {
	for _, list := range []string{`[]`, `{"components":{}}`, `{"components":null}`, `{"components":"x"}`, `null`, `"x"`, `5`, ``, `{"components":[]} x`, `{"components":[]`, `{"Components":[]}`, `{"bom":{"components":[]}}`} {
		opts := ciOpts("-", cmd.CheckImagesFormatJSON)
		opts.TagSourceFile = cmList(t, "list.json", list)
		cmWant(t, list, ciRunWith(opts, []byte(ciPod("p", "redis@"+ciD("c")))), 1, "", "Error: the image list is not a CycloneDX document with a components array\n")
	}
	opts := ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.TagSourceFile = cmList(t, "list.json", `{"components":[]}`)
	opts.TagSourceType = "text"
	// the same bytes as a text list: one line, which is no reference
	r := ciRunWith(opts, []byte(ciPod("p", "redis@"+ciD("c"))))
	if d := ciDecode(t, r.stdout); r.code != 3 || d.ObomEntries != 1 || d.ObomEntriesUnusable != 1 {
		t.Fatalf("a JSON list read as text: exit %d %+v", r.code, d)
	}
}

// The lines of a text list: blanks, tabs and carriage returns are trimmed at both ends, a line left
// empty is no entry, any other line is one entry (usable or not).
func TestCheckImagesTextListLines(t *testing.T) {
	c := ciD("c")
	text := "\tredis@" + c + "\t\n" + "  \t \r\n" + "\r\n" + "\n" + "registry.example.com/team/api@" + ciD("a") + "\r\n" + "# a comment line\n" + "\v\n" + "x y\n" + "registry.example.com/team/nodigest:0.1"
	opts := ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.TagSourceFile, opts.TagSourceType = cmList(t, "list.txt", text), "text"
	r := ciRunWith(opts, []byte(ciPod("p", "redis@"+c, "registry.example.com/team/api@"+ciD("a"), "registry.example.com/team/nodigest:0.1@"+ciD("a"))))
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.ObomEntries != 6 || d.ObomEntriesUnusable != 3 || d.Failed != 1 || d.Failures[0].Reason != "OBOM_HAS_NO_DIGEST" || d.Failures[0].Path != "spec.containers[2]" {
		t.Fatalf("got exit %d %+v", r.code, d)
	}
	// an empty text list is a list
	opts.TagSourceFile = cmList(t, "empty.txt", "\n \t\r\n")
	r = ciRunWith(opts, []byte(ciPod("p", "redis@"+c)))
	if d := ciDecode(t, r.stdout); r.code != 3 || d.ObomEntries != 0 || d.Failures[0].Reason != "NOT_IN_OBOM" {
		t.Fatalf("an empty text list: exit %d %+v", r.code, d)
	}
}

// ParseImageReference at the edges of each rule of design 3.6; every row is worked out by hand.
func TestCheckImagesParseImageReferenceEdges(t *testing.T) {
	hex := strings.Repeat("a", 64)
	for _, c := range []struct{ in, name, tag, digest string }{
		{"a", "docker.io/library/a", "", ""},
		{"a:1", "docker.io/library/a", "1", ""},
		{"a:_", "docker.io/library/a", "_", ""},
		{"a:Latest", "docker.io/library/a", "Latest", ""},
		{"a:1.2-3_4", "docker.io/library/a", "1.2-3_4", ""},
		{"a:" + strings.Repeat("x", 128), "docker.io/library/a", strings.Repeat("x", 128), ""},
		{"a@sha256:x", "docker.io/library/a", "", "sha256:x"},
		{"a@x/y", "docker.io/library/a", "", "x/y"},
		{"a:1@" + hex, "docker.io/library/a", "1", hex},
		{"1/2", "docker.io/1/2", "", ""},
		{"a.b/c", "a.b/c", "", ""},
		{"a:1/c", "a:1/c", "", ""},
		{"a:12345/c", "a:12345/c", "", ""},
		{"host:5000/team/app:v1@sha256:x", "host:5000/team/app", "v1", "sha256:x"},
		{"localhost2/x", "docker.io/localhost2/x", "", ""},
		{"LOCALHOST:5000/x", "localhost:5000/x", "", ""},
		{"localhost/a/b", "localhost/a/b", "", ""},
		{"INDEX.docker.io/library/redis", "docker.io/library/redis", "", ""},
		{"index.docker.io/redis", "docker.io/library/redis", "", ""},
		{"index.docker.io:443/redis", "index.docker.io:443/redis", "", ""},
		{"registry-1.docker.io/redis", "registry-1.docker.io/redis", "", ""},
		{"docker.io/a/b", "docker.io/a/b", "", ""},
		{"docker.io/library/a/b", "docker.io/library/a/b", "", ""},
		{"registry.example.com/x", "registry.example.com/x", "", ""},
		{"registry.example.com/library/redis", "registry.example.com/library/redis", "", ""},
		{"a-b/c--d/e__f/g.h", "docker.io/a-b/c--d/e__f/g.h", "", ""},
		{"a.b.c/d", "a.b.c/d", "", ""},
		{"host-.io/x", "host-.io/x", "", ""},
		{"host..io/x", "host..io/x", "", ""},
		{"a.b:80/x", "a.b:80/x", "", ""},
		{"0/0", "docker.io/0/0", "", ""},
		{"docker.io/" + strings.Repeat("a", 502), "docker.io/library/" + strings.Repeat("a", 502), "", ""},
		{strings.Repeat("a", 512), "docker.io/library/" + strings.Repeat("a", 512), "", ""},
	} {
		ref, ok := cmd.ParseImageReference(c.in)
		if !ok || ref != (cmd.ImageReference{Name: c.name, Tag: c.tag, Digest: c.digest}) {
			t.Fatalf("%q: want (%s, %s, %s), got %v %+v", c.in, c.name, c.tag, c.digest, ok, ref)
		}
	}
	for _, in := range []string{
		"a:" + strings.Repeat("x", 129), "a:.1", "a:-", "a:1:2", "a:b:c", "a@@b", "@", "a@b@", ":", ":1", "a:1:", "/", "//", "a b", "a\tb", "a\x00", "\u00e9", "a:\u00e9", "a/\u00e9",
		"a?b", "a#b", "a*b", "a=b", "a+b", "a~b", "a,b", "a;b", "http://a/b", "docker://a", "a:1/b:", "a/b@", "a:123456/c", "a:/c", "a:1x/c", "host.io:abc/x", "Localhost/x",
		"docker.io/A", "a___b", "a_-b", "a-_b", "a..b", "-a", "a-", ".a", "a.", "_a", "a_", "a/-b", "a/b-", "a/.b", "-host.io/x", ".host.io/x", "host.io-/x", "host.io./x",
		"a.B/c:1" + "\n", "a/b/", "/a/b", "a//b", "a/b//c", "docker.io/", "docker.io//a", "a:1@", "@sha256:" + hex, ":1@" + hex, "a/b:1/c", "a:1/b:2/c",
		strings.Repeat("a", 513), "docker.io/" + strings.Repeat("a", 503), "x\u00a0y",
	} {
		if ref, ok := cmd.ParseImageReference(in); ok {
			t.Fatalf("%q: want refused, got %+v", in, ref)
		}
	}
}
