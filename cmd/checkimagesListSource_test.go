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

package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
)

// T-4721 (task TPF-382, design 4.1): the three server sources of devops checkimages go through the
// existing fetch functions, one request per run, and the result names the source a caller relies
// on. The GraphQL endpoint is a stub that answers both list queries with the main list fixture.
func TestCheckImagesListSource(t *testing.T) {
	obom, err := os.ReadFile("../tests/checkimages/obom.cdx.json")
	if err != nil {
		t.Fatal(err)
	}
	rendered := "../tests/checkimages/pass.yaml"
	input, err := os.ReadFile(rendered)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var requests []map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Variables map[string]interface{} `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		requests = append(requests, req.Variables)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": map[string]interface{}{
			"getInstanceRevisionCycloneDxExportProg": string(obom),
			"getReleaseByReleaseVersionProgrammatic": string(obom),
		}})
	}))
	defer srv.Close()
	c, err := rearm.New(srv.URL, "id", "secret", rearm.WithoutTokenExchange())
	if err != nil {
		t.Fatal(err)
	}
	savedClient, savedDebug := apiClient, debug
	apiClient, debug = c, ""
	defer func() { apiClient, debug = savedClient, savedDebug }()

	sum := sha256.Sum256(input)
	for _, run := range []struct {
		source string
		opts   CheckImagesOptions
	}{
		{"INSTANCE", CheckImagesOptions{Instance: "11111111-1111-1111-1111-111111111111"}},
		{"KEY_INSTANCE", CheckImagesOptions{ApiKeyId: "CLUSTER__test", Namespace: "shop"}},
		{"PRODUCT", CheckImagesOptions{Product: "shop", Version: "3.1.0"}},
	} {
		mu.Lock()
		requests = nil
		mu.Unlock()
		opts := run.opts
		opts.Rendered, opts.Format = rendered, CheckImagesFormatJSON
		var stdout, stderr bytes.Buffer
		code := RunCheckImages(opts, bytes.NewReader(nil), &stdout, &stderr)
		want := fmt.Sprintf(`{"formatVersion":1,"kind":"IMAGE_CHECK","result":"PASSED","listSource":"%s","inputBytes":%d,"inputSha256":"%s","documents":5,"images":7,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":0,"failuresListed":0,"failures":[]}`+"\n",
			run.source, len(input), hex.EncodeToString(sum[:]))
		if code != 0 || stdout.String() != want || stderr.String() != "" {
			t.Fatalf("%s: got %d %q %q", run.source, code, stdout.String(), stderr.String())
		}
		mu.Lock()
		got := append([]map[string]interface{}(nil), requests...)
		mu.Unlock()
		if len(got) != 1 {
			t.Fatalf("%s: want one request, got %d", run.source, len(got))
		}
		if run.source == "KEY_INSTANCE" && (got[0]["namespace"] != "shop" || got[0]["stateType"] != "PLAN") {
			t.Fatalf("KEY_INSTANCE: variables %v", got[0])
		}
	}
}
