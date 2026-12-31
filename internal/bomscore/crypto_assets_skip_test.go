package bomscore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// CBOM-6 (FDA checker rule set 4): no COMPONENT check of the fda-premarket, cisa-2026 and ntia-2021
// profiles judges a CycloneDX component whose type is exactly cryptographic-asset. Each check counts
// such a component in componentsSkipped and names the type in skippedTypes; a check that skipped
// every component fails at 0/0 with the note "no component to judge". The structure checks still
// read every component.

// noteNoJudgedText is the literal note of the design, not the production constant.
const noteNoJudgedText = "no component to judge"

// isCompletenessCheck: a COMPONENT check of a profile other than the two fda support checks.
func isCompletenessCheck(c CheckResult) bool {
	return c.Scope == ScopeComponent && !supportCheckIDs[c.ID]
}

// cryptoAsset is a bare CycloneDX component of type cryptographic-asset: a name and a bom-ref only.
func cryptoAsset(name string) map[string]any {
	return map[string]any{"type": "cryptographic-asset", "bom-ref": name, "name": name}
}

// withCryptoAssets is full.cdx.json plus a bare crypto asset at the top level (key-top) and one
// nested in the first library (key-nested): 4 + 2 = 6 components.
func withCryptoAssets(t *testing.T) map[string]any {
	t.Helper()
	m := jsonFixture(t, "full.cdx.json")
	components := m["components"].([]any)
	first := components[0].(map[string]any)
	nested, _ := first["components"].([]any)
	first["components"] = append(nested, cryptoAsset("key-nested"))
	m["components"] = append(components, cryptoAsset("key-top"))
	return m
}

// forEachCompleteness calls f for every completeness check of every profile of r and fails when
// there is none.
func forEachCompleteness(t *testing.T, r Report, f func(c CheckResult)) {
	t.Helper()
	n := 0
	for _, p := range r.Profiles {
		for _, c := range p.Checks {
			if isCompletenessCheck(c) {
				n++
				f(c)
			}
		}
	}
	if n == 0 {
		t.Fatal("no completeness check in the report")
	}
}

// lineAfter is the line of text that follows the first line starting with prefix, or "".
func lineAfter(text, prefix string) string {
	ls := lines(text)
	for i, l := range ls {
		if strings.HasPrefix(l, prefix) && i+1 < len(ls) {
			return ls[i+1]
		}
	}
	return ""
}

// Test 1: the crypto assets are skipped and counted; the verdict and the score do not move.
func TestCryptoAssetsSkippedAndCounted(t *testing.T) {
	r := scoreOK(t, encode(t, withCryptoAssets(t)))
	if r.Input.Components != 6 {
		t.Errorf("input.components %d, want 6", r.Input.Components)
	}
	forEachCompleteness(t, r, func(c CheckResult) {
		if c.Status != StatusPass || c.Passed != 4 || c.Total != 4 || len(c.Failing) != 0 {
			t.Errorf("%s: %s %d/%d failing %v, want PASS 4/4 and none failing", c.ID, c.Status, c.Passed, c.Total, c.Failing)
		}
		assertSkipped(t, c, 2, "cryptographic-asset")
	})
	for _, key := range allProfiles {
		p := profileOf(t, r, key)
		if p.Verdict != VerdictReady || p.Score == nil || *p.Score != 100 {
			t.Errorf("%s: verdict %s score %v, want READY 100", key, p.Verdict, p.Score)
		}
	}
}

// Test 2, acceptance: the 266 crypto assets of an image CBOM do not move a verdict, a score or a
// check figure of full.cdx.json.
func TestCryptoAssetsOfImageCBOMDoNotMoveVerdict(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "cbomfixtures", "testdata", "scanner", "image.trivy0770.cdx.json"))
	if err != nil {
		t.Fatal(err)
	}
	var image map[string]any
	if err := json.Unmarshal(raw, &image); err != nil {
		t.Fatal(err)
	}
	var assets []any
	for _, e := range image["components"].([]any) {
		c := e.(map[string]any)
		if c["type"] != "cryptographic-asset" {
			continue
		}
		if _, nested := c["components"]; nested {
			t.Fatalf("fixture changed: %v nests components", c["bom-ref"])
		}
		assets = append(assets, c)
	}
	if len(assets) != 266 {
		t.Fatalf("fixture changed: %d cryptographic-asset components, want 266", len(assets))
	}

	alone := scoreOK(t, readFixture(t, "full.cdx.json"))
	m := jsonFixture(t, "full.cdx.json")
	m["components"] = append(m["components"].([]any), assets...)
	with := scoreOK(t, encode(t, m))

	for _, key := range allProfiles {
		a, w := profileOf(t, alone, key), profileOf(t, with, key)
		if a.Verdict != w.Verdict || !reflect.DeepEqual(a.Score, w.Score) {
			t.Errorf("%s: verdict %s score %v with the assets, want %s %v", key, w.Verdict, w.Score, a.Verdict, a.Score)
		}
		if len(a.Checks) != len(w.Checks) {
			t.Fatalf("%s: %d checks with the assets, want %d", key, len(w.Checks), len(a.Checks))
		}
		for i, ac := range a.Checks {
			wc := w.Checks[i]
			if ac.ID != wc.ID || ac.Status != wc.Status || ac.Passed != wc.Passed || ac.Total != wc.Total ||
				ac.Justified != wc.Justified || !reflect.DeepEqual(ac.Failing, wc.Failing) {
				t.Errorf("%s: %s %s %d/%d justified %d failing %v with the assets, want %s %s %d/%d justified %d failing %v",
					key, wc.ID, wc.Status, wc.Passed, wc.Total, wc.Justified, wc.Failing,
					ac.ID, ac.Status, ac.Passed, ac.Total, ac.Justified, ac.Failing)
			}
			if wc.Scope == ScopeComponent {
				// the two support checks skip the type too
				assertSkipped(t, wc, 266, "cryptographic-asset")
			}
		}
	}
}

// Test 3: a component nested in a crypto asset is judged by its own type.
func TestComponentNestedInCryptoAssetJudged(t *testing.T) {
	m := jsonFixture(t, "full.cdx.json")
	key := cryptoAsset("key-outer")
	key["components"] = []any{map[string]any{"type": "library", "bom-ref": "inner-lib", "name": "inner-lib"}}
	m["components"] = append(m["components"].([]any), key)
	r := scoreOK(t, encode(t, m), ProfileFDA)
	c := assertStatus(t, r, "fda.baseline.supplier-name", StatusFail)
	if !reflect.DeepEqual(c.Failing, []string{"inner-lib"}) || c.Total != 5 || c.Passed != 4 {
		t.Errorf("supplier-name: %d/%d failing %v, want 4/5 and [inner-lib]", c.Passed, c.Total, c.Failing)
	}
	assertSkipped(t, c, 1, "cryptographic-asset")
}

// Test 4: the match is exact: a near spelling or a missing type is judged, and nothing is skipped.
func TestCryptoAssetTypeExact(t *testing.T) {
	ids := []string{"fda.baseline.unique-identifier", "cisa-2026.component-identifiers", "ntia-2021.other-unique-identifiers"}
	for _, typ := range []string{"Cryptographic-Asset", "cryptographic-asset ", ""} {
		m := jsonFixture(t, "full.cdx.json")
		c := map[string]any{"bom-ref": "odd-key", "name": "odd-key"}
		if typ != "" {
			c["type"] = typ
		}
		m["components"] = append(m["components"].([]any), c)
		r := scoreOK(t, encode(t, m))
		for _, id := range ids {
			got := assertStatus(t, r, id, StatusFail)
			if !contains(got.Failing, "odd-key") || got.Total != 5 {
				t.Errorf("type %q: %s total %d failing %v, want 5 and odd-key", typ, id, got.Total, got.Failing)
			}
		}
		for _, p := range r.Profiles {
			for _, ch := range p.Checks {
				if ch.ComponentsSkipped != 0 || ch.SkippedTypes != nil {
					t.Errorf("type %q: %s skipped %d %v, want nothing skipped", typ, ch.ID, ch.ComponentsSkipped, ch.SkippedTypes)
				}
			}
		}
	}
}

// Test 5: a document of crypto assets only is NOT_READY under the three profiles.
func TestOnlyCryptoAssets(t *testing.T) {
	m := jsonFixture(t, "full.cdx.json")
	m["components"] = []any{cryptoAsset("k1"), cryptoAsset("k2"), cryptoAsset("k3")}
	r := scoreOK(t, encode(t, m))
	forEachCompleteness(t, r, func(c CheckResult) {
		if c.Status != StatusFail || c.Passed != 0 || c.Total != 0 || c.Note != noteNoJudgedText || len(c.Failing) != 0 {
			t.Errorf("%s: %s %d/%d note %q failing %v, want FAIL 0/0 with the note %q", c.ID, c.Status, c.Passed, c.Total, c.Note, c.Failing, noteNoJudgedText)
		}
		assertSkipped(t, c, 3, "cryptographic-asset")
	})
	for _, id := range []string{supportLevelID, endOfSupportID} {
		c := assertStatus(t, r, id, StatusFail)
		if c.Total != 0 || c.Note != "no supportable component" {
			t.Errorf("%s: total %d note %q, want 0 and no supportable component", id, c.Total, c.Note)
		}
	}
	for _, key := range allProfiles {
		if v := profileOf(t, r, key).Verdict; v != VerdictNotReady {
			t.Errorf("%s: verdict %s, want NOT_READY", key, v)
		}
	}
}

// Test 6: a justification does not bring a skipped component back.
func TestJustifiedCryptoAssetStaysSkipped(t *testing.T) {
	m := jsonFixture(t, "full.cdx.json")
	key := cryptoAsset("justified-key")
	key["properties"] = []any{map[string]any{"name": propJustifiedHash, "value": "DISTRIBUTION_PUBLISHES_NO_HASH"}}
	m["components"] = append(m["components"].([]any), key)
	c := checkOf(t, scoreOK(t, encode(t, m), ProfileFDA), "fda.baseline.component-hash")
	if c.Justified != 0 || c.Total != 4 {
		t.Errorf("component-hash: justified %d total %d, want 0 and 4", c.Justified, c.Total)
	}
	assertSkipped(t, c, 1, "cryptographic-asset")
}

// Test 7: the self marker is not a completeness skip.
func TestSelfMarkerNotCompletenessSkip(t *testing.T) {
	m := jsonFixture(t, "full.cdx.json")
	m["components"] = append(m["components"].([]any), map[string]any{"type": "library", "bom-ref": "own-lib", "name": "own-lib",
		"properties": []any{selfProp("true")}})
	c := assertStatus(t, scoreOK(t, encode(t, m), ProfileFDA), "fda.baseline.supplier-name", StatusFail)
	if !contains(c.Failing, "own-lib") || c.SelfComponentsSkipped != 0 {
		t.Errorf("supplier-name: failing %v selfComponentsSkipped %d, want own-lib and 0", c.Failing, c.SelfComponentsSkipped)
	}
	assertNotSkipped(t, c)
}

// Test 8: --skip-files runs first and is independent.
func TestCryptoAssetSkipWithSkipFiles(t *testing.T) {
	r, err := Score(readFixture(t, "full.types.cdx.json"), keyStrings(allProfiles), testEngineVersion, Options{SkipFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Input.ComponentsSkipped != 1 {
		t.Errorf("input.componentsSkipped %d, want 1 (the file)", r.Input.ComponentsSkipped)
	}
	forEachCompleteness(t, r, func(c CheckResult) { assertSkipped(t, c, 1, "cryptographic-asset") })
}

// Test 9: the structure checks read every component.
func TestStructureChecksReadCryptoAssets(t *testing.T) {
	r := scoreOK(t, encode(t, withCryptoAssets(t)))
	for _, id := range []string{"structure.purl-valid", "structure.no-orphans"} {
		c := checkOf(t, r, id)
		if c.Total != 6 {
			t.Errorf("%s: total %d, want 6", id, c.Total)
		}
		assertNotSkipped(t, c)
	}
}

// Test 10: SPDX is untouched: no completeness check carries a skip.
func TestCryptoAssetSkipNotInSPDX(t *testing.T) {
	forEachCompleteness(t, scoreOK(t, readFixture(t, "full.spdx.json")), func(c CheckResult) { assertNotSkipped(t, c) })
}

// Test 11: a support check never judges what the completeness checks skip.
func TestSkippedCompletenessTypesAreSupportSkipped(t *testing.T) {
	for f, types := range skippedCompletenessTypes {
		for typ := range types {
			if !skippedSupportTypes[f][typ] {
				t.Errorf("%s type %q is skipped by the completeness checks, not by the support checks", f, typ)
			}
		}
	}
	if !skippedCompletenessTypes[FormatCycloneDX]["cryptographic-asset"] || len(skippedCompletenessTypes[FormatCycloneDX]) != 1 {
		t.Errorf("CycloneDX completeness skip set %v, want cryptographic-asset only", skippedCompletenessTypes[FormatCycloneDX])
	}
	if len(skippedCompletenessTypes[FormatSPDX]) != 0 {
		t.Errorf("SPDX completeness skip set %v, want none", skippedCompletenessTypes[FormatSPDX])
	}
}

// Test 12: perJudgedComponentJ on hand-built documents.
func TestPerJudgedComponent(t *testing.T) {
	comps := func(types ...string) []Comp {
		out := make([]Comp, len(types))
		for i, typ := range types {
			out[i] = Comp{DisplayID: typ + "-" + string(rune('a'+i)), Type: typ}
		}
		return out
	}
	yes := func(*Comp) bool { return true }
	no := func(*Comp) bool { return false }
	o := perJudgedComponentJ(&Doc{Format: FormatCycloneDX, Components: comps("cryptographic-asset", "library", "cryptographic-asset", "file")}, no, yes)
	if o.Skipped != 2 || !reflect.DeepEqual(o.SkippedTypes, []string{"cryptographic-asset"}) || o.Total != 2 || o.Justified != 2 || o.Note != "" {
		t.Errorf("outcome %+v, want 2 skipped [cryptographic-asset], total 2, 2 justified, no note", o)
	}
	o = perJudgedComponent(&Doc{Format: FormatCycloneDX, Components: comps("cryptographic-asset", "cryptographic-asset")}, yes)
	if o.Skipped != 2 || o.Total != 0 || o.Passed != 0 || o.Note != noteNoJudgedText {
		t.Errorf("all skipped: %+v, want 2 skipped, total 0, the note", o)
	}
	o = perJudgedComponent(&Doc{Format: FormatCycloneDX}, yes)
	if o.Skipped != 0 || o.SkippedTypes != nil || o.Total != 0 || o.Note != "" {
		t.Errorf("empty document: %+v, want total 0, nothing skipped, no note", o)
	}
	o = perJudgedComponent(&Doc{Format: FormatSPDX, Components: comps("cryptographic-asset", "FILE")}, no)
	if o.Skipped != 0 || o.Total != 2 || len(o.Failing) != 2 {
		t.Errorf("SPDX: %+v, want nothing skipped, 0/2", o)
	}
}

// Test 13: the text report prints the skip line under a printed completeness check.
func TestCryptoAssetSkipTextLine(t *testing.T) {
	m := jsonFixture(t, "full.cdx.json")
	m["components"] = append(m["components"].([]any), cryptoAsset("key-1"),
		map[string]any{"type": "library", "bom-ref": "no-version", "name": "no-version"})
	txt := scoreOK(t, encode(t, m), ProfileFDA).Text()
	if got, want := lineAfter(txt, "  FAIL  Version String  "), "        skipped 1 components of type cryptographic-asset (not software packages)"; got != want {
		t.Errorf("line after the failing version check %q, want %q:\n%s", got, want, txt)
	}
}
