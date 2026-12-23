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
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// FDAW-436 (FDAW-428 architecture-3 3.1-3.5): a FLAT fold carries the folded node's nested
// components into the survivor at every depth, and re-points the references the carry needs
// (T-1 to T-10, T-20). Helpers come from merge_boms_test.go.

const (
	preserveMode = "PRESERVE_UNDER_NEW_ROOT"
	flattenMode  = "FLATTEN_UNDER_NEW_ROOT"
)

var carryModes = []string{preserveMode, flattenMode}

// carryLib is a library node pkg:npm/<name>@1 with the bom-ref ref ("" leaves it out) and the
// nested components kids.
func carryLib(name, ref string, kids ...obj) obj {
	c := obj{"type": "library", "name": name, "version": "1", "purl": "pkg:npm/" + name + "@1"}
	if ref != "" {
		c["bom-ref"] = ref
	}
	if len(kids) > 0 {
		c["components"] = kids
	}
	return c
}

func carryDep(ref string, on ...string) obj {
	if on == nil {
		on = []string{}
	}
	return obj{"ref": ref, "dependsOn": on}
}

func carryDoc(t *testing.T, root obj, components []obj, deps ...obj) []byte {
	t.Helper()
	doc := obj{"bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1}
	if root != nil {
		doc["metadata"] = obj{"component": root}
	}
	if components != nil {
		doc["components"] = components
	}
	if len(deps) > 0 {
		doc["dependencies"] = deps
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// carryMerge merges the documents in the order given under FLAT and mode, and fails on a
// non-zero exit.
func carryMerge(t *testing.T, mode string, docs ...[]byte) (obj, mergeRun) {
	t.Helper()
	run := runMergeBoms(cmd.MergeBomsOptions{InputFiles: writeMergeInputs(t, docs...), RootComponentMode: mode})
	if run.code != 0 {
		t.Fatalf("exit %d, stderr %q", run.code, run.stderr)
	}
	return decodeMerged(t, run.stdout), run
}

// orders runs f for the inputs A, B in both orders: "AB" and "BA".
func orders(t *testing.T, a, b []byte, f func(t *testing.T, order string, first, second []byte)) {
	t.Run("AB", func(t *testing.T) { f(t, "AB", a, b) })
	t.Run("BA", func(t *testing.T) { f(t, "BA", b, a) })
}

// depsOf maps each dependency entry's ref to its dependsOn ("" entries are kept as []).
func depsOf(t *testing.T, doc obj) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	raw, _ := doc["dependencies"].([]any)
	for _, d := range raw {
		m := d.(obj)
		ref := m["ref"].(string)
		if _, dup := out[ref]; dup {
			t.Fatalf("two dependency entries for %q", ref)
		}
		list := []string{}
		on, _ := m["dependsOn"].([]any)
		for _, r := range on {
			list = append(list, r.(string))
		}
		out[ref] = list
	}
	return out
}

func assertEntry(t *testing.T, deps map[string][]string, ref string, want ...string) {
	t.Helper()
	got, ok := deps[ref]
	if !ok {
		t.Errorf("no dependency entry for %q; entries %v", ref, deps)
		return
	}
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entry %q dependsOn %v, want %v", ref, got, want)
	}
}

func assertNoEntry(t *testing.T, deps map[string][]string, ref string) {
	t.Helper()
	if got, ok := deps[ref]; ok {
		t.Errorf("dependency entry %q -> %v, want none", ref, got)
	}
}

// nestedPurls lists the purl of each node nested directly under c, in order.
func nestedPurls(c obj) []string {
	var out []string
	for _, n := range nestedComponents(c) {
		p, _ := n["purl"].(string)
		out = append(out, p)
	}
	return out
}

func npm(names ...string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "pkg:npm/" + n + "@1"
	}
	return out
}

func assertNested(t *testing.T, label string, c obj, want []string) {
	t.Helper()
	if got := nestedPurls(c); !reflect.DeepEqual(got, want) {
		t.Errorf("%s nests %v, want %v", label, got, want)
	}
}

// topNode is the one top-level node of purl pkg:npm/<name>@1.
func topNode(t *testing.T, doc obj, name string) obj {
	t.Helper()
	return onlyComponentWith(t, topComponents(t, doc), "purl", "pkg:npm/"+name+"@1")
}

// nestedNode is the one node of purl pkg:npm/<name>@1 nested directly under c.
func nestedNode(t *testing.T, c obj, name string) obj {
	t.Helper()
	return onlyComponentWith(t, nestedComponents(c), "purl", "pkg:npm/"+name+"@1")
}

// subtreeRefs collects the bom-refs of c and every node nested under it.
func subtreeRefs(c obj, into map[string]bool) {
	if r, ok := c["bom-ref"].(string); ok {
		into[r] = true
	}
	for _, n := range nestedComponents(c) {
		subtreeRefs(n, into)
	}
}

// allRefs counts each bom-ref over the whole component tree.
func allRefs(t *testing.T, doc obj) map[string]int {
	t.Helper()
	out := map[string]int{}
	var walk func(c obj)
	walk = func(c obj) {
		if r, ok := c["bom-ref"].(string); ok {
			out[r]++
		}
		for _, n := range nestedComponents(c) {
			walk(n)
		}
	}
	for _, c := range topComponents(t, doc) {
		walk(c)
	}
	return out
}

func sameOutput(t *testing.T, label string, a, b mergeRun) {
	t.Helper()
	if x, y := blankSerial([]byte(a.stdout)), blankSerial([]byte(b.stdout)); !bytes.Equal(x, y) {
		t.Errorf("%s: the two orders differ:\n AB %s\n BA %s", label, x, y)
	}
}

// T-1: the FDAW-427 example. B's d holds n1 and n2; A's d holds nothing.
func TestMergeBomsCarryNestedBothOrders(t *testing.T) {
	a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d")}, carryDep("ra", "d"))
	b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", carryLib("n1", "n1"), carryLib("n2", "n2"))},
		carryDep("rb", "d"), carryDep("d", "n1", "n2"))
	for _, mode := range carryModes {
		t.Run(mode, func(t *testing.T) {
			runs := map[string]mergeRun{}
			for order, docs := range map[string][][]byte{"AB": {a, b}, "BA": {b, a}} {
				doc, run := carryMerge(t, mode, docs...)
				runs[order] = run
				assertNested(t, order+" d", topNode(t, doc, "d"), npm("n1", "n2"))
				assertEntry(t, depsOf(t, doc), "d", "n1", "n2")
			}
			sameOutput(t, mode, runs["AB"], runs["BA"])
		})
	}
}

// T-2: both copies hold n1 (with different hashes); each holds one more node.
func TestMergeBomsCarryNestedOverlap(t *testing.T) {
	sha256, sha1 := strings.Repeat("1", 64), strings.Repeat("2", 40)
	n1 := func(alg, content string) obj {
		c := carryLib("n1", "n1")
		c["hashes"] = []obj{{"alg": alg, "content": content}}
		return c
	}
	a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d", n1("SHA-256", sha256), carryLib("n3", "n3"))})
	b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", n1("SHA-1", sha1), carryLib("n2", "n2"))})
	orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
		doc, _ := carryMerge(t, preserveMode, first, second)
		d := topNode(t, doc, "d")
		assertNested(t, "d", d, npm("n1", "n2", "n3"))
		want := []string{"SHA-256", "SHA-1"}
		if order == "BA" {
			want = []string{"SHA-1", "SHA-256"}
		}
		if got := fieldStrings(nestedNode(t, d, "n1"), "hashes", "alg"); !reflect.DeepEqual(got, want) {
			t.Errorf("n1 hashes %v, want %v (the survivor's first)", got, want)
		}
	})
}

// T-3: the carry recurses: two and three levels.
func TestMergeBomsCarryNestedDeep(t *testing.T) {
	t.Run("two levels", func(t *testing.T) {
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d", carryLib("n1", "n1", carryLib("m1", "m1")))})
		b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", carryLib("n1", "n1", carryLib("m2", "m2")))},
			carryDep("n1", "m2"))
		runs := map[string]mergeRun{}
		orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
			doc, run := carryMerge(t, preserveMode, first, second)
			runs[order] = run
			n1 := nestedNode(t, topNode(t, doc, "d"), "n1")
			assertNested(t, "n1", n1, npm("m1", "m2"))
			assertEntry(t, depsOf(t, doc), "n1", "m2")
		})
		sameOutput(t, "two levels", runs["AB"], runs["BA"])
	})
	t.Run("three levels", func(t *testing.T) {
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d", carryLib("n1", "n1", carryLib("m", "m", carryLib("x", "x"))))})
		b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", carryLib("n1", "n1", carryLib("m", "m", carryLib("y", "y"))))},
			carryDep("m", "y"))
		runs := map[string]mergeRun{}
		orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
			doc, run := carryMerge(t, preserveMode, first, second)
			runs[order] = run
			m := nestedNode(t, nestedNode(t, topNode(t, doc, "d"), "n1"), "m")
			assertNested(t, "m", m, npm("x", "y"))
			assertEntry(t, depsOf(t, doc), "m", "y")
		})
		sameOutput(t, "three levels", runs["AB"], runs["BA"])
	})
}

// T-4: the two copies of d differ in bom-ref; edges into the folded copy from outside the kept
// holder keep today's rule.
func TestMergeBomsCarryDifferentBomRefs(t *testing.T) {
	a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "a-d"), carryLib("x", "a-x")}, carryDep("a-x", "a-d"))
	b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "b-d", carryLib("n1", "b-n1")), carryLib("y", "b-y")},
		carryDep("b-d", "b-n1"), carryDep("b-y", "b-d"))
	for _, mode := range carryModes {
		t.Run(mode, func(t *testing.T) {
			orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
				doc, _ := carryMerge(t, mode, first, second)
				kept, folded := "a-d", "b-d"
				if order == "BA" {
					kept, folded = "b-d", "a-d"
				}
				d := topNode(t, doc, "d")
				if d["bom-ref"] != kept {
					t.Errorf("d bom-ref %v, want %s (the first holder's)", d["bom-ref"], kept)
				}
				assertNested(t, "d", d, npm("n1"))
				deps := depsOf(t, doc)
				assertEntry(t, deps, kept, "b-n1")
				assertNoEntry(t, deps, folded)
				assertEntry(t, deps, "a-x", "a-d")
				assertEntry(t, deps, "b-y", "b-d")
			})
		})
	}
}

// T-5: the nested copies of n1 differ in bom-ref; the edge from the kept n1 to m survives.
func TestMergeBomsCarryNestedDifferentBomRefs(t *testing.T) {
	a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d", carryLib("n1", "a-n1"))})
	b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", carryLib("n1", "b-n1", carryLib("m", "b-m")))},
		carryDep("b-n1", "b-m"))
	orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
		doc, _ := carryMerge(t, preserveMode, first, second)
		kept, folded := "a-n1", "b-n1"
		if order == "BA" {
			kept, folded = "b-n1", "a-n1"
		}
		n1 := nestedNode(t, topNode(t, doc, "d"), "n1")
		if n1["bom-ref"] != kept {
			t.Errorf("n1 bom-ref %v, want %s", n1["bom-ref"], kept)
		}
		assertNested(t, "n1", n1, npm("m"))
		deps := depsOf(t, doc)
		assertEntry(t, deps, kept, "b-m")
		assertNoEntry(t, deps, folded)
	})
}

// T-6: nested entries with neither purl nor bom-ref are kept, ordered by their JSON; no line.
func TestMergeBomsCarryKeylessNested(t *testing.T) {
	keyless := func(name string) obj { return obj{"type": "file", "name": name} }
	names := func(c obj) []string {
		var out []string
		for _, n := range nestedComponents(c) {
			out = append(out, n["name"].(string))
		}
		return out
	}
	t.Run("different", func(t *testing.T) {
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d", keyless("k1"))})
		b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", keyless("k2"))})
		orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
			doc, run := carryMerge(t, preserveMode, first, second)
			if got := names(topNode(t, doc, "d")); !reflect.DeepEqual(got, []string{"k1", "k2"}) {
				t.Errorf("d nests %v, want [k1 k2]", got)
			}
			if run.stderr != "" {
				t.Errorf("stderr %q, want nothing", run.stderr)
			}
		})
	})
	t.Run("identical", func(t *testing.T) {
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d", keyless("k1"))})
		b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", keyless("k1"))})
		doc, run := carryMerge(t, preserveMode, a, b)
		if got := names(topNode(t, doc, "d")); !reflect.DeepEqual(got, []string{"k1", "k1"}) {
			t.Errorf("d nests %v, want [k1 k1]", got)
		}
		if run.stderr != "" {
			t.Errorf("stderr %q, want nothing", run.stderr)
		}
	})
}

// T-7: the re-point guards. (a) a carried n1 whose folded bom-ref is still carried by another
// node; (b) one bom-ref folded into two survivors of different bom-refs (ambiguous).
func TestMergeBomsCarryRepointGuards(t *testing.T) {
	t.Run("still carried", func(t *testing.T) {
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d", carryLib("n1", "a-n1")), carryLib("z", "n1")})
		b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", carryLib("n1", "n1")), carryLib("q", "q")},
			carryDep("d", "n1"), carryDep("n1", "q"))
		orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
			doc, _ := carryMerge(t, preserveMode, first, second)
			if z := topNode(t, doc, "z"); z["bom-ref"] != "n1" {
				t.Errorf("z bom-ref %v, want n1", z["bom-ref"])
			}
			nestedNode(t, topNode(t, doc, "d"), "n1")
			deps := depsOf(t, doc)
			assertEntry(t, deps, "d", "n1")
			assertEntry(t, deps, "n1", "q")
			assertNoEntry(t, deps, "a-n1")
		})
	})
	t.Run("ambiguous", func(t *testing.T) {
		m := func(name, ref string) obj { return carryLib(name, ref) }
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "a-d", m("m1", "a-m1"), m("m2", "a-m2"))})
		b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "b-d", m("m1", "r"), m("m2", "r")), carryLib("x", "x")},
			carryDep("b-d", "r"), carryDep("r", "x"))
		orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
			doc, _ := carryMerge(t, preserveMode, first, second)
			deps := depsOf(t, doc)
			kept := "a-d"
			if order == "BA" {
				kept = "b-d"
			}
			assertEntry(t, deps, kept, "r")
			assertEntry(t, deps, "r", "x")
			for ref, on := range deps {
				for _, item := range append([]string{ref}, on...) {
					if item == "a-m1" || item == "a-m2" {
						t.Errorf("entry %q -> %v names %q; r must be left as is", ref, on, item)
					}
				}
			}
		})
	})
}

// T-8: root folds. (a) same bom-ref, (b) another bom-ref, (c) a component that another input
// has as its root folds into that root whatever the order (3.3a).
func TestMergeBomsCarryRootFolds(t *testing.T) {
	appRootWith := func(ref string, kids ...obj) obj {
		r := obj{"type": "application", "bom-ref": ref, "name": "app", "version": "1.0.0", "purl": "pkg:generic/app@1.0.0"}
		if len(kids) > 0 {
			r["components"] = kids
		}
		return r
	}
	for _, variant := range []struct{ name, bRef, wantFoldLine string }{
		{"same bom-ref", "app", "app"},
		{"other bom-ref", "app-2", "app-2"},
	} {
		t.Run(variant.name, func(t *testing.T) {
			a := carryDoc(t, appRootWith("app"), nil)
			b := carryDoc(t, appRootWith(variant.bRef, carryLib("part", "part")), nil, carryDep(variant.bRef, "part"))
			for _, mode := range carryModes {
				t.Run(mode, func(t *testing.T) {
					doc, run := carryMerge(t, mode, a, b)
					app := onlyComponentWith(t, topComponents(t, doc), "purl", "pkg:generic/app@1.0.0")
					assertNested(t, "app", app, npm("part"))
					deps := depsOf(t, doc)
					wantLine := "merge-boms: input 1 root \"" + variant.wantFoldLine + "\" folds into root of input 0 (key \"pkg:generic/app@1.0.0\"); " +
						"fields outside the fold (supplier, description) are the survivor's; nested components are carried\n"
					if run.stderr != wantLine {
						t.Errorf("stderr %q, want %q", run.stderr, wantLine)
					}
					if mode == preserveMode {
						assertEntry(t, deps, "app", "part")
						assertNoEntry(t, deps, "app-2")
						wantRoots := []string{"app"}
						if variant.bRef == "app-2" {
							wantRoots = []string{"app", "app-2"}
						}
						if got := mergedRootDependsOn(t, doc); !reflect.DeepEqual(got, wantRoots) {
							t.Errorf("merged root dependsOn %v, want %v", got, wantRoots)
						}
					} else {
						if got := mergedRootDependsOn(t, doc); !reflect.DeepEqual(got, []string{"part"}) {
							t.Errorf("merged root dependsOn %v, want [part]", got)
						}
						assertNoEntry(t, deps, "app")
						assertNoEntry(t, deps, "app-2")
					}
				})
			}
		})
	}
	for _, variant := range []struct{ name, cRef, bD string }{
		{"root case", "d", "d"},
		{"root case c-root", "c-root", "b-d"},
	} {
		t.Run(variant.name, func(t *testing.T) {
			b := carryDoc(t, appRoot("rb"),
				[]obj{carryLib("d", variant.bD, carryLib("n1", "n1"), carryLib("n2", "n2")), carryLib("x", "x")},
				carryDep("rb", variant.bD, "x"), carryDep(variant.bD, "n1", "n2"))
			cRoot := carryLib("d", variant.cRef)
			cRoot["type"] = "application"
			cRoot["description"] = "C's root"
			c := carryDoc(t, cRoot, []obj{carryLib("x", "x")}, carryDep(variant.cRef, "x"))
			for _, mode := range carryModes {
				t.Run(mode, func(t *testing.T) {
					orders(t, b, c, func(t *testing.T, order string, first, second []byte) {
						doc, _ := carryMerge(t, mode, first, second)
						d := topNode(t, doc, "d")
						if d["bom-ref"] != variant.cRef || d["description"] != "C's root" || d["type"] != "application" {
							t.Errorf("d %v, want C's root's fields", d)
						}
						assertNested(t, "d", d, npm("n1", "n2"))
						deps := depsOf(t, doc)
						if mode == preserveMode {
							assertEntry(t, deps, variant.cRef, "n1", "n2", "x")
							assertEntry(t, deps, "rb", variant.bD, "x")
						} else {
							assertNoEntry(t, deps, variant.cRef)
							want := []string{variant.bD, "n1", "n2", "x"}
							if got := mergedRootDependsOn(t, doc); !reflect.DeepEqual(got, want) {
								t.Errorf("merged root dependsOn %v, want %v", got, want)
							}
						}
					})
				})
			}
		})
	}
}

// T-9: repeats of one key in one holder's list fold only when that list is rebuilt.
func TestMergeBomsCarryRepeatsInOneList(t *testing.T) {
	a := filepath.Join(mergeBomsFixtures, "carry-repeats-a.cdx.json")
	b := filepath.Join(mergeBomsFixtures, "carry-repeats-b.cdx.json")
	merge := func(t *testing.T, paths ...string) obj {
		run := runMergeBoms(cmd.MergeBomsOptions{InputFiles: paths})
		if run.code != 0 {
			t.Fatalf("exit %d, stderr %q", run.code, run.stderr)
		}
		return decodeMerged(t, run.stdout)
	}
	t.Run("A first", func(t *testing.T) {
		doc := merge(t, a, b)
		if got := fieldStrings(topNode(t, doc, "d"), "components", "bom-ref"); !reflect.DeepEqual(got, []string{"n1-1", "n1-2"}) {
			t.Errorf("d nests %v, want both n1 as given", got)
		}
		assertEntry(t, depsOf(t, doc), "n1-2", "x")
	})
	t.Run("B first", func(t *testing.T) {
		doc := merge(t, b, a)
		if got := fieldStrings(topNode(t, doc, "d"), "components", "bom-ref"); !reflect.DeepEqual(got, []string{"n1-1"}) {
			t.Errorf("d nests %v, want one n1 (n1-1)", got)
		}
		deps := depsOf(t, doc)
		assertEntry(t, deps, "n1-1", "x")
		assertNoEntry(t, deps, "n1-2")
		if allRefs(t, doc)["n1-2"] != 0 {
			t.Errorf("a node still carries n1-2")
		}
		for ref, on := range deps {
			for _, item := range on {
				if item == "n1-2" {
					t.Errorf("entry %q -> %v names n1-2", ref, on)
				}
			}
		}
	})
	t.Run("A alone", func(t *testing.T) {
		doc := merge(t, a)
		if got := fieldStrings(topNode(t, doc, "d"), "components", "bom-ref"); !reflect.DeepEqual(got, []string{"n1-1", "n1-2"}) {
			t.Errorf("d nests %v, want both n1 as given", got)
		}
	})
}

// T-10: a survivor without a bom-ref takes the carrying duplicate's.
func TestMergeBomsCarrySurvivorWithoutBomRef(t *testing.T) {
	a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "")})
	b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "b-d", carryLib("n1", "n1"))}, carryDep("b-d", "n1"))
	orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
		doc, _ := carryMerge(t, preserveMode, first, second)
		d := topNode(t, doc, "d")
		if d["bom-ref"] != "b-d" {
			t.Errorf("d bom-ref %v, want b-d", d["bom-ref"])
		}
		assertNested(t, "d", d, npm("n1"))
		assertEntry(t, depsOf(t, doc), "b-d", "n1")
	})
}

// T-20 (F-4): the carried entries arrive whole: their edges to a component both SBOMs list under
// different bom-refs name the kept copy.
func TestMergeBomsCarryEntriesWhole(t *testing.T) {
	bDoc := func(t *testing.T, extra ...obj) []byte {
		comps := append([]obj{carryLib("d", "b-d", carryLib("n1", "b-n1")), carryLib("lodash", "b-l")}, extra...)
		return carryDoc(t, appRoot("rb"), comps,
			carryDep("rb", "b-d", "b-l"), carryDep("b-d", "b-n1", "b-l"), carryDep("b-n1", "b-l"))
	}
	// keptD's subtree entries must not name folded.
	noItemUnder := func(t *testing.T, doc obj, deps map[string][]string, folded string) {
		t.Helper()
		under := map[string]bool{}
		subtreeRefs(topNode(t, doc, "d"), under)
		for ref := range under {
			for _, item := range deps[ref] {
				if item == folded {
					t.Errorf("entry %q -> %v names the folded %q", ref, deps[ref], folded)
				}
			}
		}
	}
	t.Run("whole", func(t *testing.T) {
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "a-d"), carryLib("lodash", "a-l")}, carryDep("ra", "a-d", "a-l"))
		b := bDoc(t)
		for _, mode := range carryModes {
			t.Run(mode, func(t *testing.T) {
				orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
					doc, _ := carryMerge(t, mode, first, second)
					deps := depsOf(t, doc)
					keptD, keptL, foldedL := "a-d", "a-l", "b-l"
					if order == "BA" {
						keptD, keptL, foldedL = "b-d", "b-l", "a-l"
					}
					want := []string{"b-n1", keptL}
					sort.Strings(want)
					assertEntry(t, deps, "b-n1", keptL)
					assertEntry(t, deps, keptD, want...)
					noItemUnder(t, doc, deps, foldedL)
					if mode == preserveMode {
						if order == "AB" {
							assertEntry(t, deps, "rb", "b-d", "b-l")
						} else {
							assertEntry(t, deps, "ra", "a-d", "a-l")
						}
					}
				})
			})
		}
	})
	t.Run("lodash is A's root", func(t *testing.T) {
		aRoot := carryLib("lodash", "a-root")
		aRoot["type"] = "application"
		a := carryDoc(t, aRoot, []obj{carryLib("d", "a-d")}, carryDep("a-root", "a-d"))
		b := bDoc(t)
		for _, mode := range carryModes {
			t.Run(mode, func(t *testing.T) {
				orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
					doc, _ := carryMerge(t, mode, first, second)
					if order == "AB" {
						assertEntry(t, depsOf(t, doc), "b-n1", "a-root")
					} else {
						assertEntry(t, depsOf(t, doc), "b-n1", "b-l")
					}
				})
			})
		}
	})
	t.Run("ambiguous", func(t *testing.T) {
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "a-d"), carryLib("lodash", "a-l"), carryLib("lodash2", "a-l2")})
		b := bDoc(t, carryLib("lodash2", "b-l"))
		doc, _ := carryMerge(t, preserveMode, a, b)
		assertEntry(t, depsOf(t, doc), "b-n1", "b-l")
	})
	t.Run("still carried", func(t *testing.T) {
		a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "a-d"), carryLib("lodash", "a-l"), carryLib("other", "b-l")})
		b := bDoc(t)
		orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
			doc, _ := carryMerge(t, preserveMode, first, second)
			assertEntry(t, depsOf(t, doc), "b-n1", "b-l")
			if o := topNode(t, doc, "other"); o["bom-ref"] != "b-l" {
				t.Errorf("other bom-ref %v, want b-l", o["bom-ref"])
			}
		})
	})
}
