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

// devops checkimages, mutation round (task TPF-384): the walk of design 3.4, the closed table of
// built-in workloads, the nearest object, the four cases of an image field, and the order of the
// failures. Every expectation is written out.

// cmGroupOf is the API group of an apiVersion as design 3.4 words it: the text in front of the
// first /, the empty group when there is none.
func cmGroupOf(apiVersion string) string {
	if i := strings.Index(apiVersion, "/"); i >= 0 {
		return apiVersion[:i]
	}
	return ""
}

// The table of built-in workloads is exactly the nine pairs, compared exactly: a pattern text fails
// in a pair of the table and only there, whatever the version after the group says.
func TestCheckImagesBuiltInTableIsExactlyNinePairs(t *testing.T) {
	table := map[string]string{"Pod": "", "PodTemplate": "", "ReplicationController": "", "Deployment": "apps", "StatefulSet": "apps",
		"DaemonSet": "apps", "ReplicaSet": "apps", "Job": "batch", "CronJob": "batch"}
	kinds := []string{"Pod", "PodTemplate", "ReplicationController", "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Widget", "pod", "DEPLOYMENT"}
	versions := []string{"v1", "apps/v1", "batch/v1", "example.com/v1", "apps/v1beta2/x", "apps", "Apps/v1", "batch", "policy/v1", "/v1", "extensions/v1beta1", "v1/apps"}
	var in strings.Builder
	type pair struct{ kind, apiVersion string }
	var failing []pair
	counted := 0
	for _, k := range kinds {
		for _, v := range versions {
			if in.Len() > 0 {
				in.WriteString("---\n")
			}
			counted++
			fmt.Fprintf(&in, "apiVersion: %s\nkind: %s\nmetadata:\n  name: n\nspec:\n  containers:\n  - name: c\n    image: \"!*:latest\"\n", v, k)
			if g, ok := table[k]; ok && g == cmGroupOf(v) {
				failing = append(failing, pair{k, v})
			}
		}
	}
	r := ciStdin(in.String(), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	// the pairs that match: the three core kinds in the four versions without a group (v1, apps and batch without a slash, /v1),
	// the four apps kinds in the two apps versions, the two batch kinds in batch/v1
	if len(failing) != 3*4+4*2+2*1 {
		t.Fatalf("the test's own table gives %d failing pairs", len(failing))
	}
	if r.code != 3 || d.Documents != counted || d.Images != len(failing) || d.PatternsNotChecked != counted-len(failing) || d.Failed != len(failing) || len(d.Failures) != len(failing) {
		t.Fatalf("exit %d: documents %d, images %d, patterns %d, failed %d; want %d failing of %d", r.code, d.Documents, d.Images, d.PatternsNotChecked, d.Failed, len(failing), counted)
	}
	got := 0
	for _, f := range d.Failures {
		// the failures come in document order, so the n-th failure is the n-th pair of failing
		if f.Reason != "BAD_REFERENCE" || f.ObjectKind != failing[got].kind || f.Image != "!*:latest" {
			t.Fatalf("failure %d: want kind %s (apiVersion %s), got %+v", got, failing[got].kind, failing[got].apiVersion, f)
		}
		got++
	}
}

// The object of a field is the nearest mapping above it that holds a text under apiVersion and a
// text under kind; its name and namespace are its own, and only texts count.
func TestCheckImagesNearestObjectDecidesWhoIsJudgedAndNamed(t *testing.T) {
	pattern := `"!*:latest"`
	input := strings.Join([]string{
		// 1: a Deployment: a nested mapping whose apiVersion is no text is no object, so the Deployment stays the object
		"apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: outer\n  namespace: shop\nspec:\n  template:\n    apiVersion: 5\n    kind: Widget\n    spec:\n      containers:\n      - name: c\n        image: " + pattern + "\n",
		// 2: a nested custom object inside a Deployment is the object: its pattern is counted, not judged
		"apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: outer\nspec:\n  template:\n    apiVersion: example.com/v1\n    kind: Widget\n    spec:\n      containers:\n      - name: c\n        image: " + pattern + "\n",
		// 3: a Pod nested in a custom object is the object: its pattern fails, with its own kind and name
		"apiVersion: example.com/v1\nkind: Widget\nmetadata:\n  name: outer\nspec:\n  pod:\n    apiVersion: v1\n    kind: Pod\n    metadata:\n      name: inner\n      namespace: ns2\n    spec:\n      containers:\n      - name: c\n        image: " + pattern + "\n",
		// 4: a kind that is no text makes no object: the Widget outside stays the object, so the pattern is counted
		"apiVersion: example.com/v1\nkind: Widget\nmetadata:\n  name: outer\nspec:\n  pod:\n    apiVersion: v1\n    kind: 7\n    spec:\n      containers:\n      - name: c\n        image: " + pattern + "\n",
		// 5: no kind at all
		"apiVersion: example.com/v1\nkind: Widget\nspec:\n  pod:\n    apiVersion: v1\n    spec:\n      containers:\n      - name: c\n        image: " + pattern + "\n",
		// 6: the nested object has no metadata: its name and namespace are empty, not the outer object's
		"apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: outer\n  namespace: shop\nspec:\n  inner:\n    apiVersion: v1\n    kind: Pod\n    spec:\n      containers:\n      - name: c\n        image: unlisted/x:1\n",
		// 7: metadata whose name is no text and whose namespace is a text
		"apiVersion: v1\nkind: Pod\nmetadata:\n  name: 5\n  namespace: ns7\nspec:\n  containers:\n  - name: c\n    image: unlisted/x:1\n",
		// 8: metadata that is no mapping
		"apiVersion: v1\nkind: Pod\nmetadata:\n- name: p8\nspec:\n  containers:\n  - name: c\n    image: unlisted/x:1\n",
		// 9: a name that is no text and a namespace that is no text
		"apiVersion: v1\nkind: Pod\nmetadata:\n  name: [a]\n  namespace: {b: c}\nspec:\n  containers:\n  - name: 5\n    image: unlisted/x:1\n",
	}, "---\n")
	r := ciStdin(input, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	want := []ciFailure{
		{"BAD_REFERENCE", "!*:latest", []string{}, 1, "Deployment", "shop", "outer", "spec.template.spec.containers[0]", "c"},
		{"BAD_REFERENCE", "!*:latest", []string{}, 3, "Pod", "ns2", "inner", "spec.pod.spec.containers[0]", "c"},
		{"NOT_IN_OBOM", "unlisted/x:1", []string{}, 6, "Pod", "", "", "spec.inner.spec.containers[0]", "c"},
		{"NOT_IN_OBOM", "unlisted/x:1", []string{}, 7, "Pod", "ns7", "", "spec.containers[0]", "c"},
		{"NOT_IN_OBOM", "unlisted/x:1", []string{}, 8, "Pod", "", "", "spec.containers[0]", "c"},
		{"NOT_IN_OBOM", "unlisted/x:1", []string{}, 9, "Pod", "", "", "spec.containers[0]", ""},
	}
	if r.code != 3 || d.Documents != 9 || d.Images != 6 || d.PatternsNotChecked != 3 || d.Failed != 6 || len(d.Failures) != 6 {
		t.Fatalf("exit %d: %+v", r.code, d)
	}
	for i, w := range want {
		f := d.Failures[i]
		if f.Reason != w.Reason || f.Image != w.Image || f.Document != w.Document || f.ObjectKind != w.ObjectKind || f.ObjectNamespace != w.ObjectNamespace ||
			f.ObjectName != w.ObjectName || f.Path != w.Path || f.Container != w.Container || len(f.ObomDigests) != 0 {
			t.Fatalf("failure %d: want %+v, got %+v", i, w, f)
		}
	}
}

// The four cases of an image field: absent is counted and not judged; a text is judged (the empty
// one too); anything else is an image with the empty text and fails as BAD_REFERENCE. The same for
// the reference of an image volume; entries and volumes that are not mappings are not read.
func TestCheckImagesFourCasesOfAnImageField(t *testing.T) {
	var b strings.Builder
	b.WriteString("apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n")
	for i, v := range []string{"", "null", "5", "true", "[a, b]", "{repository: x}", `""`, "1.5", "{}"} {
		fmt.Fprintf(&b, "  - name: c%d\n    image: %s\n", i, v)
	}
	b.WriteString("  - name: absent\n    imagePullPolicy: Always\n")
	b.WriteString("  - plain text\n  - null\n  - [nested]\n")
	b.WriteString("  initContainers: not a list\n  ephemeralContainers: {image: unlisted/x:1}\n  volumes:\n")
	b.WriteString("  - name: v0\n  - name: v1\n    image: {pullPolicy: Always}\n  - name: v2\n    image: just text\n  - name: v3\n    image: {reference: 5}\n  - name: v4\n    image: {reference: null}\n  - name: v5\n    image: {reference: {a: b}}\n  - name: v6\n    image: {reference: \"\"}\n  - plain\n  - image: {reference: unlisted/vol:1}\n")
	r := ciStdin(b.String(), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	// the nine non-text values and the empty text of the first list are images with the empty text; the volumes v3 to v6 as well;
	// the second text of the last volume (no name) is an image
	if r.code != 3 || d.Documents != 1 || d.Images != 9+4+1 || d.ContainersWithoutImage != 1+1 || d.PatternsNotChecked != 0 || d.Failed != 14 {
		t.Fatalf("exit %d: %+v", r.code, d)
	}
	for i := 0; i < 9; i++ {
		f := d.Failures[i]
		if f.Reason != "BAD_REFERENCE" || f.Image != "" || f.Path != fmt.Sprintf("spec.containers[%d]", i) || f.Container != fmt.Sprintf("c%d", i) {
			t.Fatalf("failure %d: %+v", i, f)
		}
	}
	for i, name := range []string{"v3", "v4", "v5", "v6"} {
		f := d.Failures[9+i]
		if f.Reason != "BAD_REFERENCE" || f.Image != "" || f.Container != name || f.Path != fmt.Sprintf("spec.volumes[%d].image", 3+i) {
			t.Fatalf("volume %s: %+v", name, f)
		}
	}
	if f := d.Failures[13]; f.Reason != "NOT_IN_OBOM" || f.Image != "unlisted/vol:1" || f.Container != "" || f.Path != "spec.volumes[8].image" {
		t.Fatalf("the nameless volume: %+v", f)
	}
}

// The failures come in walk order: a mapping's own lists first, in the fixed order of containers,
// initContainers, ephemeralContainers and volumes, then every value with the keys in ascending byte
// order, lists element by element.
func TestCheckImagesWalkOrder(t *testing.T) {
	pod := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n" +
		"  volumes:\n  - name: v\n    image: {reference: unlisted/volume:1}\n" +
		"  ephemeralContainers:\n  - name: e\n    image: unlisted/ephemeral:1\n" +
		"  initContainers:\n  - name: i\n    image: unlisted/init:1\n" +
		"  containers:\n  - name: c\n    image: unlisted/container:1\n" +
		"  z:\n    containers:\n    - {name: z, image: unlisted/z:1}\n" +
		"  a:\n    containers:\n    - {name: a, image: unlisted/a:1}\n" +
		"  B:\n    containers:\n    - {name: B, image: unlisted/upper:1}\n" +
		"  _:\n    containers:\n    - {name: u, image: unlisted/underscore:1}\n" +
		"  \"1\":\n    containers:\n    - {name: one, image: unlisted/one:1}\n" +
		"  nest:\n  - [{containers: [{name: n0, image: unlisted/n0:1}]}, {containers: [{name: n1, image: unlisted/n1:1}]}]\n" +
		"  - containers: [{name: n2, image: unlisted/n2:1}]\n"
	r := ciStdin(pod, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	var images, paths []string
	for _, f := range d.Failures {
		images = append(images, strings.TrimSuffix(strings.TrimPrefix(f.Image, "unlisted/"), ":1"))
		paths = append(paths, f.Path)
	}
	wantImages := "container init ephemeral volume one upper underscore a n0 n1 n2 z"
	wantPaths := "spec.containers[0] spec.initContainers[0] spec.ephemeralContainers[0] spec.volumes[0].image spec.1.containers[0] spec.B.containers[0] spec._.containers[0] spec.a.containers[0] " +
		"spec.nest[0][0].containers[0] spec.nest[0][1].containers[0] spec.nest[1].containers[0] spec.z.containers[0]"
	if r.code != 3 || strings.Join(images, " ") != wantImages || strings.Join(paths, " ") != wantPaths {
		t.Fatalf("exit %d:\nimages %v\npaths  %v", r.code, images, paths)
	}
}
