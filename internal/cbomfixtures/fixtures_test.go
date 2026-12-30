// Package cbomfixtures holds the CBOM test fixtures (testdata/) and their checks. It has no
// non-test Go file, so nothing of it is compiled into the CLI.
package cbomfixtures

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// repoToken is the token that stands for one copy of the fixture set in manifest.json.
type repoToken string

const (
	tokenRebom   repoToken = "REBOM"
	tokenBackend repoToken = "BACKEND"
	tokenCLI     repoToken = "CLI"
	tokenActions repoToken = "ACTIONS"
)

const (
	testdataDir   = "testdata"
	verdictSuffix = ":strength"
)

var (
	allTokens       = []repoToken{tokenRebom, tokenBackend, tokenCLI, tokenActions}
	verdictPrefixes = []string{"cdx:crypto:pqc:", "cdx:crypto:cnsa:", "cdx:crypto:agility:"}
	r2Path          = regexp.MustCompile(`(^|[ "'=:\t\n])(/home/|/root/|/tmp/|/Users/|/img/)`)
	r2Word          = regexp.MustCompile(`(?i)saas|claude`)
)

type counts struct {
	CryptoAssets    int            `json:"cryptoAssets"`
	ByAssetType     map[string]int `json:"byAssetType"`
	ByDepth         map[string]int `json:"byDepth"`
	OtherComponents int            `json:"otherComponents"`
	ExpectedRows    int            `json:"expectedRows"`
}

type manifestFile struct {
	Path              string      `json:"path"`
	Sha256            string      `json:"sha256"`
	In                []repoToken `json:"in"`
	Counts            *counts     `json:"counts"`
	DroppedProperties *struct {
		Count      int `json:"count"`
		Components int `json:"components"`
	} `json:"droppedProperties"`
}

type manifest struct {
	Files []manifestFile `json:"files"`
}

func loadManifest(t *testing.T) manifest {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(testdataDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return m
}

func listFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(testdataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(testdataDir, path)
			if err != nil {
				return err
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk testdata: %v", err)
	}
	sort.Strings(out)
	return out
}

func readJSON(t *testing.T, path string) any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(testdataDir, path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return v
}

func walkComponents(components any, depth int, fn func(c map[string]any, depth int)) {
	list, ok := components.([]any)
	if !ok {
		return
	}
	for _, item := range list {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fn(c, depth)
		walkComponents(c["components"], depth+1, fn)
	}
}

func collectStrings(v any, out *[]string) {
	switch x := v.(type) {
	case string:
		*out = append(*out, x)
	case []any:
		for _, e := range x {
			collectStrings(e, out)
		}
	case map[string]any:
		for k, e := range x {
			*out = append(*out, k)
			collectStrings(e, out)
		}
	}
}

func isVerdict(name string) bool {
	for _, p := range verdictPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return strings.HasSuffix(name, verdictSuffix)
}

func verdictNames(c map[string]any) []string {
	var names []string
	props, _ := c["properties"].([]any)
	for _, p := range props {
		if pm, ok := p.(map[string]any); ok {
			if name, ok := pm["name"].(string); ok && isVerdict(name) {
				names = append(names, name)
			}
		}
	}
	return names
}

func fixtureDocs(files []string) []string {
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, ".json") && f != "manifest.json" {
			out = append(out, f)
		}
	}
	return out
}

// Case 1: every manifest entry kept in this repository exists with its sha256, nothing unlisted
// is here, every token is known, and no secret/ file is here.
func TestManifestAndFilesAgree(t *testing.T) {
	m := loadManifest(t)
	listed := map[string]bool{}
	for _, f := range m.Files {
		own := false
		for _, tok := range f.In {
			known := false
			for _, k := range allTokens {
				known = known || tok == k
			}
			if !known {
				t.Errorf("%s: unknown token %q", f.Path, tok)
			}
			own = own || tok == tokenCLI
		}
		if !own {
			continue
		}
		listed[f.Path] = true
		data, err := os.ReadFile(filepath.Join(testdataDir, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Errorf("%s: %v", f.Path, err)
			continue
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != f.Sha256 {
			t.Errorf("%s: sha256 %s, manifest %s", f.Path, got, f.Sha256)
		}
	}
	for _, p := range listFiles(t) {
		if strings.HasPrefix(p, "secret/") {
			t.Errorf("%s: secret/ files are not kept in this repository", p)
		}
		if p != "manifest.json" && !listed[p] {
			t.Errorf("%s: not listed in the manifest for CLI", p)
		}
	}
}

// Case 2: counts of each fixture equal the manifest and the design's literals.
func TestCounts(t *testing.T) {
	expected := map[string]counts{
		"scanner/backend.cbomkit3-beta3.cdx.json":                  {4, map[string]int{"algorithm": 3, "related-crypto-material": 1}, map[string]int{"0": 4}, 0, 27},
		"scanner/backend.cdxgen13120.crypto.cdx.json":              {4, map[string]int{"algorithm": 4}, map[string]int{"0": 4}, 0, 27},
		"scanner/rebom-backend.cdxgen13120.crypto.cdx.json":        {3, map[string]int{"algorithm": 3}, map[string]int{"0": 3}, 0, 14},
		"scanner/rearm-cli.cdxgen13120.crypto.unfiltered.cdx.json": {86, map[string]int{"related-crypto-material": 81, "algorithm": 3, "protocol": 1, "certificate": 1}, map[string]int{"0": 86}, 0, 116},
		"scanner/rearm-cli.cdxgen13120.crypto.cdx.json":            {6, map[string]int{"algorithm": 3, "protocol": 1, "certificate": 1, "related-crypto-material": 1}, map[string]int{"0": 6}, 0, 18},
		"scanner/image.trivy0770.cdx.json":                         {266, map[string]int{"certificate": 118, "related-crypto-material": 136, "algorithm": 12}, map[string]int{"0": 266}, 17, 305},
		"curated/backend.curated.cdx.json":                         {37, map[string]int{"algorithm": 31, "protocol": 6}, map[string]int{"0": 37}, 0, 112},
		"curated/rebom-backend.curated.cdx.json":                   {16, map[string]int{"algorithm": 9, "protocol": 7}, map[string]int{"0": 16}, 0, 30},
		"curated/rearm-cli.curated.cdx.json":                       {37, map[string]int{"algorithm": 28, "protocol": 9}, map[string]int{"0": 37}, 0, 54},
		"handwritten/nested-crypto.cdx.json":                       {10, map[string]int{"algorithm": 7, "related-crypto-material": 1, "certificate": 1, "protocol": 1}, map[string]int{"0": 6, "1": 1, "2": 2, "3": 1}, 3, 6},
	}
	var cdxFiles []string
	for _, p := range listFiles(t) {
		if strings.HasSuffix(p, ".cdx.json") {
			cdxFiles = append(cdxFiles, p)
		}
	}
	if len(cdxFiles) != len(expected) {
		t.Fatalf("%d CycloneDX fixtures, expected %d: %v", len(cdxFiles), len(expected), cdxFiles)
	}
	m := loadManifest(t)
	byPath := map[string]manifestFile{}
	for _, f := range m.Files {
		byPath[f.Path] = f
	}
	for path, want := range expected {
		doc, _ := readJSON(t, path).(map[string]any)
		got := counts{ByAssetType: map[string]int{}, ByDepth: map[string]int{}}
		walkComponents(doc["components"], 0, func(c map[string]any, depth int) {
			if c["type"] == "cryptographic-asset" {
				got.CryptoAssets++
				cp, _ := c["cryptoProperties"].(map[string]any)
				assetType, _ := cp["assetType"].(string)
				got.ByAssetType[assetType]++
				got.ByDepth[strconv.Itoa(depth)]++
			} else {
				got.OtherComponents++
			}
		})
		tsv, err := os.ReadFile(filepath.Join(testdataDir, strings.TrimSuffix(path, ".cdx.json")+".expected.tsv"))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		got.ExpectedRows = len(strings.Split(strings.TrimSuffix(string(tsv), "\n"), "\n")) - 1
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: counts %+v, expected %+v", path, got, want)
		}
		entry, ok := byPath[path]
		if !ok || entry.Counts == nil || !reflect.DeepEqual(*entry.Counts, want) {
			t.Errorf("%s: manifest counts %+v, expected %+v", path, entry.Counts, want)
		}
	}
}

// Case 6, R2: no local path prefix and no internal name in fixtures, lists, manifest and README.
func TestRuleR2(t *testing.T) {
	files := listFiles(t)
	breaks := func(s string) bool { return r2Path.MatchString(s) || r2Word.MatchString(s) }
	for _, path := range fixtureDocs(files) {
		var strs []string
		collectStrings(readJSON(t, path), &strs)
		for _, s := range strs {
			if breaks(s) {
				t.Errorf("%s: R2 broken by a string", path)
			}
		}
	}
	for _, path := range files {
		if strings.HasSuffix(path, ".expected.tsv") || path == "manifest.json" || path == "README.txt" {
			data, err := os.ReadFile(filepath.Join(testdataDir, filepath.FromSlash(path)))
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			if breaks(string(data)) {
				t.Errorf("%s: R2 broken", path)
			}
		}
	}
}

// Case 6, R3: plain ASCII, no CR, final newline, every file of the directory.
func TestRuleR3(t *testing.T) {
	for _, path := range listFiles(t) {
		data, err := os.ReadFile(filepath.Join(testdataDir, filepath.FromSlash(path)))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for i, b := range data {
			if b > 0x7f || b == '\r' {
				t.Errorf("%s: byte %d is 0x%02x", path, i, b)
				break
			}
		}
		if !bytes.HasSuffix(data, []byte("\n")) {
			t.Errorf("%s: no final newline", path)
		}
	}
}

// Case 6, R6: no verdict property outside handwritten/; the removal counts and the invented
// verdicts of the nested sample keep the rule from passing on nothing.
func TestRuleR6(t *testing.T) {
	for _, path := range fixtureDocs(listFiles(t)) {
		if strings.HasPrefix(path, "handwritten/") {
			continue
		}
		doc, _ := readJSON(t, path).(map[string]any)
		var found []string
		if md, ok := doc["metadata"].(map[string]any); ok {
			if root, ok := md["component"].(map[string]any); ok {
				found = append(found, verdictNames(root)...)
			}
		}
		walkComponents(doc["components"], 0, func(c map[string]any, _ int) { found = append(found, verdictNames(c)...) })
		if len(found) > 0 {
			t.Errorf("%s: verdict properties %v", path, found)
		}
	}
	m := loadManifest(t)
	dropped := map[string][2]int{
		"scanner/backend.cdxgen13120.crypto.cdx.json":              {8, 2},
		"scanner/rebom-backend.cdxgen13120.crypto.cdx.json":        {8, 2},
		"scanner/rearm-cli.cdxgen13120.crypto.unfiltered.cdx.json": {14, 3},
		"scanner/rearm-cli.cdxgen13120.crypto.cdx.json":            {14, 3},
	}
	for _, f := range m.Files {
		want, ok := dropped[f.Path]
		if !ok {
			continue
		}
		delete(dropped, f.Path)
		if f.DroppedProperties == nil || f.DroppedProperties.Count != want[0] || f.DroppedProperties.Components != want[1] {
			t.Errorf("%s: droppedProperties %+v, expected %v", f.Path, f.DroppedProperties, want)
		}
	}
	if len(dropped) > 0 {
		t.Errorf("manifest lacks %v", dropped)
	}
	nested, _ := readJSON(t, "handwritten/nested-crypto.cdx.json").(map[string]any)
	byRef := map[string][]string{}
	walkComponents(nested["components"], 0, func(c map[string]any, _ int) {
		if names := verdictNames(c); len(names) > 0 {
			ref, _ := c["bom-ref"].(string)
			byRef[ref] = names
		}
	})
	wantNested := map[string][]string{
		"crypto/algorithm/rsa-2048-sig": {"cdx:crypto:pqc:class", "cdx:crypto:pqc:deprecatedAfter", "cdx:crypto:pqc:disallowedAfter", "cdx:crypto:cnsa:status"},
		"crypto/algorithm/aes-256-gcm":  {"cdx:crypto:agility:callSites"},
		"crypto/algorithm/sha-256":      {"cdx:golem:crypto:strength"},
	}
	if !reflect.DeepEqual(byRef, wantNested) {
		t.Errorf("nested verdict properties %v, expected %v", byRef, wantNested)
	}
}
