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
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// CBOM-22: a FLAT merge keeps top-level cryptographic assets without purl or bom-ref, unites
// the provides lists of one ref, and moves the input roots' provides to the merged root under
// FLATTEN_UNDER_NEW_ROOT. Inputs are the CBOM fixtures, read as they are (variants are built in
// memory). Helpers come from merge_boms_test.go and merge_boms_carry_test.go.

const (
	cryptoFixtureDir   = "../internal/cbomfixtures/testdata"
	cryptoAssetType    = "cryptographic-asset"
	nestedCryptoFile   = "handwritten/nested-crypto.cdx.json"
	rebomScannerFile   = "scanner/rebom-backend.cdxgen13120.crypto.cdx.json"
	rebomCuratedFile   = "curated/rebom-backend.curated.cdx.json"
	rebomRootRef       = "pkg:npm/rebom-backend@0.1.0"
	cryptoMergedPurl   = "pkg:generic/merged@1.0.0"
	rootFoldLineMarker = "folds into root of input"
)

func cryptoFixture(t *testing.T, rel string) string {
	t.Helper()
	p := filepath.Join(cryptoFixtureDir, filepath.FromSlash(rel))
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture %s: %v", rel, err)
	}
	return p
}

func readCryptoFixture(t *testing.T, rel string) obj {
	t.Helper()
	b, err := os.ReadFile(cryptoFixture(t, rel))
	if err != nil {
		t.Fatal(err)
	}
	var doc obj
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("fixture %s: %v", rel, err)
	}
	return doc
}

// cryptoMerge merges the fixture files in the order given under FLAT and mode and fails on a
// non-zero exit. The merged root gets cryptoMergedPurl as purl and bom-ref.
func cryptoMerge(t *testing.T, mode string, rels ...string) (obj, mergeRun) {
	t.Helper()
	paths := make([]string, len(rels))
	for i, r := range rels {
		paths[i] = cryptoFixture(t, r)
	}
	return cryptoMergePaths(t, mode, paths...)
}

func cryptoMergePaths(t *testing.T, mode string, paths ...string) (obj, mergeRun) {
	t.Helper()
	run := runMergeBoms(cmd.MergeBomsOptions{InputFiles: paths, RootComponentMode: mode, Purl: cryptoMergedPurl})
	if run.code != 0 {
		t.Fatalf("exit %d, stderr %q", run.code, run.stderr)
	}
	return decodeMerged(t, run.stdout), run
}

// cryptoAssetsOf is every cryptographic asset of the document at any depth, under
// metadata.component and under components.
func cryptoAssetsOf(doc obj) []obj {
	var out []obj
	var walk func(c obj)
	walk = func(c obj) {
		if c["type"] == cryptoAssetType {
			out = append(out, c)
		}
		for _, k := range nestedComponents(c) {
			walk(k)
		}
	}
	if md, ok := doc["metadata"].(obj); ok {
		if root, ok := md["component"].(obj); ok {
			for _, k := range nestedComponents(root) {
				walk(k)
			}
		}
	}
	raw, _ := doc["components"].([]any)
	for _, r := range raw {
		walk(r.(obj))
	}
	return out
}

func bomRefOf(c obj) string {
	s, _ := c["bom-ref"].(string)
	return s
}

func purlOf(c obj) string {
	s, _ := c["purl"].(string)
	return s
}

// keylessCryptoTop is the top-level crypto assets with neither purl nor bom-ref.
func keylessCryptoTop(t *testing.T, doc obj) []obj {
	t.Helper()
	var out []obj
	for _, c := range topComponents(t, doc) {
		if c["type"] == cryptoAssetType && bomRefOf(c) == "" && purlOf(c) == "" {
			out = append(out, c)
		}
	}
	return out
}

// sortedJSON encodes each value and returns the encodings sorted, for comparing as sets.
func sortedJSON(t *testing.T, vals []any) []string {
	t.Helper()
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	sort.Strings(out)
	return out
}

// providesOf maps each dependency entry's ref to its provides; an entry without the key maps to
// nil, so has reports whether the entry exists.
func providesOf(t *testing.T, doc obj) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	raw, _ := doc["dependencies"].([]any)
	for _, d := range raw {
		m := d.(obj)
		ref := m["ref"].(string)
		if _, dup := out[ref]; dup {
			t.Fatalf("two dependency entries for %q", ref)
		}
		var list []string
		if p, ok := m["provides"].([]any); ok {
			list = []string{}
			for _, r := range p {
				list = append(list, r.(string))
			}
		}
		out[ref] = list
	}
	return out
}

func assertProvides(t *testing.T, label string, prov map[string][]string, ref string, want []string) {
	t.Helper()
	got, ok := prov[ref]
	if !ok {
		t.Errorf("%s: no dependency entry for %q", label, ref)
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: entry %q provides %v, want %v", label, ref, got, want)
	}
}

// rootProvides is the provides list of the root's entry in the fixture, as written.
func rootProvides(t *testing.T, doc obj) []string {
	t.Helper()
	root := doc["metadata"].(obj)["component"].(obj)["bom-ref"].(string)
	p, ok := providesOf(t, doc)[root]
	if !ok {
		t.Fatalf("fixture has no entry for its root %q", root)
	}
	return p
}

func sortedUnion(lists ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range lists {
		for _, s := range l {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

// nestedCryptoKeyless is N4 and N5 of nested-crypto: its top-level keyless crypto assets.
func nestedCryptoKeyless(t *testing.T) []any {
	t.Helper()
	var out []any
	for _, c := range topComponents(t, readCryptoFixture(t, nestedCryptoFile)) {
		if c["type"] == cryptoAssetType && bomRefOf(c) == "" && purlOf(c) == "" {
			out = append(out, c["cryptoProperties"])
		}
	}
	if len(out) != 2 {
		t.Fatalf("nested-crypto holds %d keyless crypto assets, want 2", len(out))
	}
	return out
}

func assertKeylessAES(t *testing.T, doc obj, want []any) {
	t.Helper()
	keyless := keylessCryptoTop(t, doc)
	var got []any
	for _, c := range keyless {
		if c["name"] != "AES" {
			t.Errorf("keyless crypto asset named %v, want AES", c["name"])
		}
		got = append(got, c["cryptoProperties"])
	}
	if g, w := sortedJSON(t, got), sortedJSON(t, want); !reflect.DeepEqual(g, w) {
		t.Errorf("keyless AES cryptoProperties %v, want %v", g, w)
	}
}

// 4.1 case 1: the keyless AES assets of nested-crypto are kept, after every keyed component,
// with no drop line, in each root mode.
func TestMergeBomsCryptoKeylessKept(t *testing.T) {
	want := nestedCryptoKeyless(t)
	for _, mode := range carryModes {
		t.Run(mode, func(t *testing.T) {
			doc, run := cryptoMerge(t, mode, nestedCryptoFile)
			assertKeylessAES(t, doc, want)
			if n := len(cryptoAssetsOf(doc)); n != 10 {
				t.Errorf("%d crypto assets over all depths, want 10", n)
			}
			lastKeyed, firstKeyless := -1, -1
			for i, c := range topComponents(t, doc) {
				if bomRefOf(c) != "" || purlOf(c) != "" {
					lastKeyed = i
				} else if firstKeyless < 0 {
					firstKeyless = i
				}
			}
			if firstKeyless < 0 || firstKeyless < lastKeyed {
				t.Errorf("first keyless component at %d, last keyed at %d: keyless must come after", firstKeyless, lastKeyed)
			}
			if strings.Contains(run.stderr, "Dropping component 'AES'") {
				t.Errorf("stderr drops AES: %q", run.stderr)
			}
		})
	}
}

// 4.1 case 2: the same file twice still gives exactly two keyless AES (equal encodings are
// written once).
func TestMergeBomsCryptoIdenticalKeylessOnce(t *testing.T) {
	want := nestedCryptoKeyless(t)
	for _, mode := range carryModes {
		t.Run(mode, func(t *testing.T) {
			doc, _ := cryptoMerge(t, mode, nestedCryptoFile, nestedCryptoFile)
			if n := len(keylessCryptoTop(t, doc)); n != 2 {
				t.Errorf("%d keyless crypto assets, want 2", n)
			}
			assertKeylessAES(t, doc, want)
			if n := len(cryptoAssetsOf(doc)); n != 10 {
				t.Errorf("%d crypto assets over all depths, want 10", n)
			}
		})
	}
}

// 4.1 case 3: a keyless library is still dropped with today's two lines; a keyless crypto asset
// beside it is kept.
func TestMergeBomsCryptoOtherKeylessStillDropped(t *testing.T) {
	asset := obj{"type": cryptoAssetType, "name": "ChaCha20", "cryptoProperties": obj{
		"assetType": "algorithm", "algorithmProperties": obj{"primitive": "stream-cipher"}}}
	paths := writeMergeInputs(t, mergeBomDoc(t, appRoot("r0"),
		obj{"type": "library", "name": "nokey", "version": "1"}, asset))
	for _, mode := range carryModes {
		t.Run(mode, func(t *testing.T) {
			doc, run := cryptoMergePaths(t, mode, paths...)
			wantErr := "Warning: Dropping component 'nokey' (type: library) - missing both PackageURL and BOMRef\n" +
				"Warning: Dropped 1 component(s) without identifiers\n"
			if run.stderr != wantErr {
				t.Errorf("stderr %q, want %q", run.stderr, wantErr)
			}
			if got := componentsWith(topComponents(t, doc), "name", "nokey"); len(got) != 0 {
				t.Errorf("keyless library kept: %v", got)
			}
			kept := keylessCryptoTop(t, doc)
			if len(kept) != 1 || kept[0]["name"] != "ChaCha20" {
				t.Fatalf("keyless crypto assets %v, want the one ChaCha20", kept)
			}
			if !reflect.DeepEqual(kept[0]["cryptoProperties"], asset["cryptoProperties"]) {
				t.Errorf("cryptoProperties %v, want %v", kept[0]["cryptoProperties"], asset["cryptoProperties"])
			}
		})
	}
}

// rebomProvides is the 19 refs the two rebom-backend inputs' root entries provide, sorted.
func rebomProvides(t *testing.T) []string {
	t.Helper()
	scanner := rootProvides(t, readCryptoFixture(t, rebomScannerFile))
	curated := rootProvides(t, readCryptoFixture(t, rebomCuratedFile))
	all := sortedUnion(scanner, curated)
	if len(scanner) != 3 || len(curated) != 16 || len(all) != 19 {
		t.Fatalf("fixture provides: scanner %d, curated %d, union %d; want 3, 16, 19", len(scanner), len(curated), len(all))
	}
	curatedPrefixed := 0
	for _, r := range all {
		if strings.HasPrefix(r, "curated/") {
			curatedPrefixed++
		}
	}
	if curatedPrefixed != 16 {
		t.Fatalf("%d curated/ refs in the union, want 16", curatedPrefixed)
	}
	return all
}

var rebomOrders = map[string][]string{
	"scanner-curated": {rebomScannerFile, rebomCuratedFile},
	"curated-scanner": {rebomCuratedFile, rebomScannerFile},
}

// 4.1 case 4: under PRESERVE the shared root ref's entry provides the union of both inputs, the
// same in both orders.
func TestMergeBomsCryptoProvidesPreserve(t *testing.T) {
	want := rebomProvides(t)
	for name, files := range rebomOrders {
		t.Run(name, func(t *testing.T) {
			doc, _ := cryptoMerge(t, preserveMode, files...)
			assertProvides(t, name, providesOf(t, doc), rebomRootRef, want)
		})
	}
}

// 4.1 case 5: under FLATTEN the merged root's entry provides what the input roots provided, and
// no entry is left for the input root; nested-crypto's library entries keep theirs.
func TestMergeBomsCryptoProvidesFlatten(t *testing.T) {
	want := rebomProvides(t)
	for name, files := range rebomOrders {
		t.Run(name, func(t *testing.T) {
			doc, _ := cryptoMerge(t, flattenMode, files...)
			prov := providesOf(t, doc)
			assertProvides(t, name, prov, cryptoMergedPurl, want)
			if _, ok := prov[rebomRootRef]; ok {
				t.Errorf("an entry for the input root %q is left", rebomRootRef)
			}
		})
	}
	t.Run("nested-crypto", func(t *testing.T) {
		doc, _ := cryptoMerge(t, flattenMode, nestedCryptoFile)
		prov := providesOf(t, doc)
		assertProvides(t, "merged root", prov, cryptoMergedPurl, []string{
			"crypto/algorithm/rsa-2048-pke", "crypto/algorithm/rsa-2048-sig", "crypto/algorithm/rsa-pkcs1-sha256"})
		assertProvides(t, "L1", prov, "pkg:generic/libalpha@1.0.0", []string{"crypto/algorithm/aes-256-gcm"})
		assertProvides(t, "L2", prov, "pkg:generic/libbeta@2.0.0", []string{"crypto/algorithm/sha-256"})
		if _, ok := prov["pkg:generic/nested-sample@1.0.0"]; ok {
			t.Errorf("an entry for the input root is left")
		}
	})
}

// 4.1 case 6: inputs without any provides give an output without the key, in either mode (the
// documents of TestMergeBomsCarryNestedBothOrders).
func TestMergeBomsCryptoNoNewProvidesKey(t *testing.T) {
	a := carryDoc(t, appRoot("ra"), []obj{carryLib("d", "d")}, carryDep("ra", "d"))
	b := carryDoc(t, appRoot("rb"), []obj{carryLib("d", "d", carryLib("n1", "n1"), carryLib("n2", "n2"))},
		carryDep("rb", "d"), carryDep("d", "n1", "n2"))
	for _, mode := range carryModes {
		t.Run(mode, func(t *testing.T) {
			_, run := carryMerge(t, mode, a, b)
			if strings.Contains(run.stdout, `"provides"`) {
				t.Errorf("output holds a provides key:\n%s", run.stdout)
			}
		})
	}
}

// 4.1 case 7: two assets of one bom-ref fold first-wins, with the first input's cryptoProperties.
func TestMergeBomsCryptoSameBomRefFirstWins(t *testing.T) {
	asset := func(param string) obj {
		return obj{"type": cryptoAssetType, "bom-ref": "crypto/algorithm/x", "name": "x", "cryptoProperties": obj{
			"assetType": "algorithm", "algorithmProperties": obj{"primitive": "ae", "parameterSetIdentifier": param}}}
	}
	a := mergeBomDoc(t, appRoot("ra"), asset("128"))
	b := mergeBomDoc(t, appRoot("rb"), asset("256"))
	orders(t, a, b, func(t *testing.T, order string, first, second []byte) {
		want := "128"
		if order == "BA" {
			want = "256"
		}
		doc, _ := cryptoMergePaths(t, preserveMode, writeMergeInputs(t, first, second)...)
		assets := cryptoAssetsOf(doc)
		if len(assets) != 1 {
			t.Fatalf("%d crypto assets, want 1", len(assets))
		}
		cp := assets[0]["cryptoProperties"].(obj)["algorithmProperties"].(obj)
		if cp["parameterSetIdentifier"] != want {
			t.Errorf("parameterSetIdentifier %v, want %s (the first input's)", cp["parameterSetIdentifier"], want)
		}
	})
}

// inputAssetsByRef maps the bom-ref of every crypto asset of the fixture files to the asset.
func inputAssetsByRef(t *testing.T, rels ...string) map[string]obj {
	t.Helper()
	out := map[string]obj{}
	for _, rel := range rels {
		for _, c := range cryptoAssetsOf(readCryptoFixture(t, rel)) {
			ref := bomRefOf(c)
			if ref == "" {
				continue
			}
			if _, dup := out[ref]; dup {
				t.Fatalf("%s: two crypto assets with bom-ref %q", rel, ref)
			}
			out[ref] = c
		}
	}
	return out
}

// 4.1 case 8: the curated root equals the scanner root and folds into it once; all 19 assets
// keep their cryptoProperties and properties, in both orders.
func TestMergeBomsCryptoCuratedRootEqualsSbomRoot(t *testing.T) {
	inputs := inputAssetsByRef(t, rebomScannerFile, rebomCuratedFile)
	if len(inputs) != 19 {
		t.Fatalf("%d input crypto assets with a bom-ref, want 19", len(inputs))
	}
	for name, files := range rebomOrders {
		t.Run(name, func(t *testing.T) {
			doc, run := cryptoMerge(t, preserveMode, files...)
			if got := componentsWith(topComponents(t, doc), "purl", rebomRootRef); len(got) != 1 {
				t.Errorf("%d top-level components with purl %q, want 1", len(got), rebomRootRef)
			}
			if n := strings.Count(run.stderr, rootFoldLineMarker); n != 1 {
				t.Errorf("%d root fold lines, want 1; stderr %q", n, run.stderr)
			}
			assets := cryptoAssetsOf(doc)
			if len(assets) != 19 {
				t.Errorf("%d crypto assets, want 19", len(assets))
			}
			for _, c := range assets {
				in, ok := inputs[bomRefOf(c)]
				if !ok {
					t.Errorf("crypto asset %q is in no input", bomRefOf(c))
					continue
				}
				for _, field := range []string{"cryptoProperties", "properties"} {
					if !reflect.DeepEqual(c[field], in[field]) {
						t.Errorf("%s: %s %v, want %v", bomRefOf(c), field, c[field], in[field])
					}
				}
			}
		})
	}
}

// 4.1 case 9: each CycloneDX 1.6 fixture merged alone keeps as many crypto assets as it holds,
// and each one with a bom-ref keeps its cryptoProperties.
func TestMergeBomsCryptoRoundTrip(t *testing.T) {
	var rels []string
	for _, dir := range []string{"scanner", "curated", "handwritten"} {
		matches, err := filepath.Glob(filepath.Join(cryptoFixtureDir, dir, "*.cdx.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			rel := dir + "/" + filepath.Base(m)
			if readCryptoFixture(t, rel)["specVersion"] == "1.6" {
				rels = append(rels, rel)
			}
		}
	}
	if len(rels) < 9 {
		t.Fatalf("%d CycloneDX 1.6 fixtures found, want at least 9: %v", len(rels), rels)
	}
	for _, rel := range rels {
		t.Run(rel, func(t *testing.T) {
			in := cryptoAssetsOf(readCryptoFixture(t, rel))
			byRef := inputAssetsByRef(t, rel)
			doc, _ := cryptoMerge(t, preserveMode, rel)
			out := cryptoAssetsOf(doc)
			if len(out) != len(in) {
				t.Errorf("%d crypto assets out, %d in", len(out), len(in))
			}
			seen := 0
			for _, c := range out {
				ref := bomRefOf(c)
				if ref == "" {
					continue
				}
				seen++
				want, ok := byRef[ref]
				if !ok {
					t.Errorf("crypto asset %q is not in the input", ref)
					continue
				}
				if !reflect.DeepEqual(c["cryptoProperties"], want["cryptoProperties"]) {
					g, _ := json.Marshal(c["cryptoProperties"])
					w, _ := json.Marshal(want["cryptoProperties"])
					t.Errorf("%s: cryptoProperties\n got %s\nwant %s", ref, g, w)
				}
			}
			if seen != len(byRef) {
				t.Errorf("%d crypto assets with a bom-ref out, %d in", seen, len(byRef))
			}
		})
	}
}
