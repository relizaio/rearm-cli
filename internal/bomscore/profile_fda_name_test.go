package bomscore

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// A report asked for under the older name is the golden report with only the key replaced.
func TestFDAOldNameReport(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "golden", "fda-premarket.cdx.json"))
	if err != nil {
		t.Fatal(err)
	}
	newKey, oldKey := []byte(`"key": "fda-premarket"`), []byte(`"key": "fda"`)
	if n := bytes.Count(want, newKey); n != 1 {
		t.Fatalf("%d profile keys in the golden report, want 1", n)
	}
	want = bytes.Replace(want, newKey, oldKey, 1)
	if got := reportJSON(t, scoreOK(t, readFixture(t, "full.cdx.json"), ProfileFDAOld)); !bytes.Equal(got, want) {
		t.Errorf("the report asked for as fda differs from the golden report in more than its key:\n%s", got)
	}
}

// Both names in one call give one entry, under the first name.
func TestFDABothNamesScoredOnce(t *testing.T) {
	data := readFixture(t, "full.cdx.json")
	for _, names := range [][]ProfileKey{{ProfileFDA, ProfileFDAOld}, {ProfileFDAOld, ProfileFDA}} {
		r := scoreOK(t, data, names...)
		if len(r.Profiles) != 1 || r.Profiles[0].Key != names[0] {
			t.Errorf("%v: profiles %+v, want one entry under %s", names, r.Profiles, names[0])
		}
	}
}
