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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round 2 (task TPF-384): a list file that is valid JSON but holds a
// number that does not fit a float64 (1e309). The decoder reads the rest of the document and then
// reports the number as an error; the check must treat the list as unreadable (exit 1 and the
// error line, nothing on stdout) and never go on with the part of the list that was decoded.

func TestCheckImagesListWithANumberOutOfRange(t *testing.T) {
	component := func(extra string) string {
		return `{"type":"container","name":"registry.example.com/team/api","hashes":[{"alg":"SHA-256","content":"` + strings.Repeat("a", 64) + `"}]` + extra + `}`
	}
	manifest := []byte("apiVersion: v1\nkind: Pod\nmetadata: {name: ok}\nspec:\n  containers:\n  - {name: api, image: registry.example.com/team/api@" + ciD("a") + "}\n")
	for _, c := range []struct {
		name    string
		list    string
		refused bool
	}{
		{"1e308 in a component is read", `{"components":[` + component(`,"x":1e308`) + `]}`, false},
		{"-1e308 in a component is read", `{"components":[` + component(`,"x":-1e308`) + `]}`, false},
		{"1e309 in a component", `{"components":[` + component(`,"x":1e309`) + `]}`, true},
		{"-1e309 in a component", `{"components":[` + component(`,"x":-1e309`) + `]}`, true},
		{"1e999 in a component", `{"components":[` + component(`,"x":1e999`) + `]}`, true},
		{"1e999 as the hash content", `{"components":[{"type":"container","name":"registry.example.com/team/api","hashes":[{"alg":"SHA-256","content":1e999}]}]}`, true},
		{"1e999 next to the components", `{"version":1e999,"components":[` + component("") + `]}`, true},
		{"1e999 after the components", `{"components":[` + component("") + `],"version":1e999}`, true},
		{"1e999 in a nested list", `{"components":[` + component("") + `],"y":[[1e999]]}`, true},
		{"1e999 in a component that is not a container", `{"components":[{"type":"library","name":"x","version":1e999},` + component("") + `]}`, true},
	} {
		path := filepath.Join(t.TempDir(), "list.json")
		if err := os.WriteFile(path, []byte(c.list), 0o600); err != nil {
			t.Fatal(err)
		}
		o := cmd.CheckImagesOptions{Rendered: "-", Format: cmd.CheckImagesFormatJSON, TagSourceFile: path, TagSourceType: "cyclonedx"}
		r := ciRunWith(o, manifest)
		if c.refused {
			if r.code != 1 || r.stdout != "" || r.stderr != "Error: the image list is not a CycloneDX document with a components array\n" {
				t.Fatalf("%s: want exit 1, no stdout and the list error, got exit %d, stdout %.200q, stderr %q", c.name, r.code, r.stdout, r.stderr)
			}
			continue
		}
		d := ciDecode(t, r.stdout)
		if r.code != 0 || r.stderr != "" || d.Result != "PASSED" || d.ObomEntries != 1 || d.Images != 1 || d.Failed != 0 {
			t.Fatalf("%s: want a pass with one entry, got exit %d, stderr %q, %+v", c.name, r.code, r.stderr, d)
		}
	}
}
