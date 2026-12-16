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
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round 2 (task TPF-384): a document that the YAML reader accepts
// and the JSON decoder refuses. The YAML reader refuses more than 10000 levels of flow sequences;
// the JSON decoder behind it refuses more than 10000 levels in all (the root mapping, the block
// mappings above the sequences and the sequences). So a document with a root mapping and 10000
// flow sequences (10001 levels) is read by the first and refused by the second, and so is one with
// 9999 sequences under a second mapping; 10001 sequences are refused by the first. A refused
// document must be counted and fail the check (exit 3, UNREADABLE_DOCUMENT); it must never be
// dropped and never hide another document.

// cdDocument is a Pod document with the field x nested in n flow sequences and, when image is not
// empty, one container with that image.
func cdDocument(n int, image string) string {
	d := "apiVersion: v1\nkind: Pod\nmetadata: {name: deep}\nx: " + strings.Repeat("[", n) + strings.Repeat("]", n) + "\n"
	if image != "" {
		d += "spec:\n  containers:\n  - {name: c, image: " + image + "}\n"
	}
	return d
}

// cdUnderSpec is a Pod document with the field spec.x nested in n flow sequences and, when image
// is not empty, one container with that image under spec.
func cdUnderSpec(n int, image string) string {
	d := "apiVersion: v1\nkind: Pod\nmetadata: {name: deep}\nspec:\n"
	if image != "" {
		d += "  containers:\n  - {name: c, image: " + image + "}\n"
	}
	return d + "  x: " + strings.Repeat("[", n) + strings.Repeat("]", n) + "\n"
}

const cdListed = "apiVersion: v1\nkind: Pod\nmetadata: {name: ok}\nspec:\n  containers:\n  - {name: api, image: registry.example.com/team/api@sha256:" +
	"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}\n"

func TestCheckImagesDeepDocumentIsUnreadable(t *testing.T) {
	unlisted := "apiVersion: v1\nkind: Pod\nmetadata: {name: other}\nspec:\n  containers:\n  - {name: u, image: unlisted/deep:1}\n"
	for _, c := range []struct {
		name                      string
		input                     string
		documents, images, failed int
		unreadable                []int // the documents that fail as UNREADABLE_DOCUMENT
		notInList                 []int // the documents that fail as NOT_IN_OBOM
	}{
		{"deep alone", cdDocument(10000, ""), 1, 0, 1, []int{1}, nil},
		{"deep alone, 10001 levels (the YAML reader refuses)", cdDocument(10001, ""), 1, 0, 1, []int{1}, nil},
		{"deep alone, 12000 levels (the YAML reader refuses)", cdDocument(12000, ""), 1, 0, 1, []int{1}, nil},
		{"9999 levels under spec", cdUnderSpec(9999, ""), 1, 0, 1, []int{1}, nil},
		{"deep with an image field in it", cdDocument(10000, "registry.example.com/team/api@"+ciD("a")), 1, 0, 1, []int{1}, nil},
		{"readable then deep", cdListed + "---\n" + cdDocument(10000, ""), 2, 1, 1, []int{2}, nil},
		{"deep then readable", cdDocument(10000, "") + "---\n" + cdListed, 2, 1, 1, []int{1}, nil},
		{"deep then an unlisted image", cdDocument(10000, "") + "---\n" + unlisted, 2, 1, 2, []int{1}, []int{2}},
		{"an unlisted image then deep", unlisted + "---\n" + cdDocument(10000, ""), 2, 1, 2, []int{2}, []int{1}},
		{"deep, an unlisted image, deep", cdDocument(10000, "") + "---\n" + unlisted + "---\n" + cdDocument(10001, ""), 3, 1, 3, []int{1, 3}, []int{2}},
	} {
		for _, format := range []cmd.CheckImagesFormat{cmd.CheckImagesFormatJSON, cmd.CheckImagesFormatText} {
			r := ciStdin(c.input, format)
			if r.code != 3 || r.stderr != "" {
				t.Fatalf("%s (%s): want exit 3 and no stderr, got %d %q", c.name, format, r.code, r.stderr)
			}
			if format == cmd.CheckImagesFormatText {
				if !strings.HasPrefix(r.stdout, ciL("FAILED", c.images, c.failed, c.documents, 0)+"\n") {
					t.Fatalf("%s: text form %.300q", c.name, r.stdout)
				}
				for _, n := range c.unreadable {
					if !strings.Contains(r.stdout, fmt.Sprintf("\nFAILED UNREADABLE_DOCUMENT document %d\n", n)) {
						t.Fatalf("%s: no unreadable line for document %d: %.400q", c.name, n, r.stdout)
					}
				}
				continue
			}
			d := ciDecode(t, r.stdout)
			if d.Result != "FAILED" || d.Documents != c.documents || d.Images != c.images || d.Failed != c.failed || len(d.Failures) != c.failed {
				t.Fatalf("%s: %+v", c.name, d)
			}
			var gotUnreadable, gotNotInList []int
			for _, f := range d.Failures {
				switch f.Reason {
				case "UNREADABLE_DOCUMENT":
					gotUnreadable = append(gotUnreadable, f.Document)
				case "NOT_IN_OBOM":
					gotNotInList = append(gotNotInList, f.Document)
				default:
					t.Fatalf("%s: unexpected failure %+v", c.name, f)
				}
			}
			if fmt.Sprint(gotUnreadable) != fmt.Sprint(c.unreadable) || fmt.Sprint(gotNotInList) != fmt.Sprint(c.notInList) {
				t.Fatalf("%s: unreadable %v (want %v), not in the list %v (want %v)", c.name, gotUnreadable, c.unreadable, gotNotInList, c.notInList)
			}
		}
	}
}

// The depth boundary of the decoder: 9999 sequences under the root mapping are read (the unlisted
// image in the document is judged), 10000 are refused before the walk; with the sequences under
// spec the same holds one level lower.
func TestCheckImagesDeepDocumentBoundary(t *testing.T) {
	unlisted := "unlisted/deep:1"
	read := ciStdin(cdDocument(9999, unlisted), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, read.stdout)
	if read.code != 3 || d.Documents != 1 || d.Images != 1 || d.Failed != 1 || len(d.Failures) != 1 ||
		d.Failures[0].Reason != "NOT_IN_OBOM" || d.Failures[0].Document != 1 || d.Failures[0].Image != unlisted {
		t.Fatalf("9999 levels: exit %d, %+v", read.code, d)
	}
	refused := ciStdin(cdDocument(10000, unlisted), cmd.CheckImagesFormatJSON)
	d = ciDecode(t, refused.stdout)
	if refused.code != 3 || d.Documents != 1 || d.Images != 0 || d.Failed != 1 || len(d.Failures) != 1 ||
		d.Failures[0].Reason != "UNREADABLE_DOCUMENT" || d.Failures[0].Document != 1 || d.Failures[0].Image != "" {
		t.Fatalf("10000 levels: exit %d, %+v", refused.code, d)
	}
	read = ciStdin(cdUnderSpec(9998, unlisted), cmd.CheckImagesFormatJSON)
	d = ciDecode(t, read.stdout)
	if read.code != 3 || d.Documents != 1 || d.Images != 1 || d.Failed != 1 || len(d.Failures) != 1 || d.Failures[0].Reason != "NOT_IN_OBOM" {
		t.Fatalf("9998 levels under spec: exit %d, %+v", read.code, d)
	}
	refused = ciStdin(cdUnderSpec(9999, unlisted), cmd.CheckImagesFormatJSON)
	d = ciDecode(t, refused.stdout)
	if refused.code != 3 || d.Documents != 1 || d.Images != 0 || d.Failed != 1 || len(d.Failures) != 1 || d.Failures[0].Reason != "UNREADABLE_DOCUMENT" {
		t.Fatalf("9999 levels under spec: exit %d, %+v", refused.code, d)
	}
	// 9999 levels with the listed image only: the check passes, so the refusal above is the depth
	// and not the size of the input.
	ok := ciStdin(cdListed+"---\n"+cdDocument(9999, ""), cmd.CheckImagesFormatJSON)
	d = ciDecode(t, ok.stdout)
	if ok.code != 0 || d.Result != "PASSED" || d.Documents != 2 || d.Images != 1 || d.Failed != 0 {
		t.Fatalf("9999 levels beside a listed image: exit %d, %+v", ok.code, d)
	}
}
