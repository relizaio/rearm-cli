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

// CBOM-6 (FDA checker rule set 4): through RunBomScore, the completeness checks skip and count
// the cryptographic-asset of full.types.cdx.json.
func TestBomScoreCryptoAssetsSkipped(t *testing.T) {
	run := runBomScore(cmd.BomScoreOptions{Profiles: []string{"fda-premarket"}, Format: "json"}, bomScoreFixture(t, "full.types.cdx.json"))
	if run.code != 0 || !strings.Contains(run.stdout, `"ruleSetVersion": "4"`) {
		t.Fatalf("exit %d stdout %.300q, want 0 and ruleSetVersion 4", run.code, run.stdout)
	}
	var report struct {
		Profiles []struct {
			Checks []struct {
				ID                string   `json:"id"`
				ComponentsSkipped int      `json:"componentsSkipped"`
				SkippedTypes      []string `json:"skippedTypes"`
			} `json:"checks"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal([]byte(run.stdout), &report); err != nil || len(report.Profiles) != 1 {
		t.Fatalf("report: %v, %d profiles, want one", err, len(report.Profiles))
	}
	found := false
	for _, c := range report.Profiles[0].Checks {
		if c.ID != "fda.baseline.supplier-name" {
			continue
		}
		found = true
		if c.ComponentsSkipped != 1 || len(c.SkippedTypes) != 1 || c.SkippedTypes[0] != "cryptographic-asset" {
			t.Errorf("fda.baseline.supplier-name: componentsSkipped %d skippedTypes %v, want 1 [cryptographic-asset]", c.ComponentsSkipped, c.SkippedTypes)
		}
	}
	if !found {
		t.Error("no fda.baseline.supplier-name check in the report")
	}
	if !strings.Contains(run.stdout, `"componentsSkipped": 1,`) {
		t.Errorf("stdout %.300q, want the text \"componentsSkipped\": 1", run.stdout)
	}
}
