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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
)

// The server sources of devops checkimages, one by one: which operation each one asks, with which
// variables, and which source the result names. The GraphQL endpoint is a stub that records the
// requests and answers every list query with the main list fixture. A key id that is not an
// instance or cluster key names no source.
//
// The body runs in a child of the test binary: a command that goes wrong in the source it asks
// ends its process with exit 1 (as the command does), and the parent turns that into a failure of
// this test with the child's own lines, instead of the end of the test binary.
func TestCheckImagesListSourceRequests(t *testing.T) {
	if os.Getenv("CHECKIMAGES_SOURCES_CHILD") == "" {
		child := exec.Command(os.Args[0], "-test.run=^TestCheckImagesListSourceRequests$", "-test.count=1")
		child.Env = append(os.Environ(), "CHECKIMAGES_SOURCES_CHILD=1")
		out, err := child.CombinedOutput()
		if err != nil {
			t.Fatalf("the sources, run in a child: %v\n%s", err, out)
		}
		return
	}
	obom, err := os.ReadFile("../tests/checkimages/obom.cdx.json")
	if err != nil {
		t.Fatal(err)
	}
	type request struct {
		Query     string                 `json:"query"`
		Variables map[string]interface{} `json:"variables"`
	}
	var mu sync.Mutex
	var requests []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		requests = append(requests, req)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": map[string]interface{}{
			"getInstanceRevisionCycloneDxExportProg": string(obom),
			"getReleaseByReleaseVersionProgrammatic": string(obom),
			"getLatestReleaseProgrammaticCdx":        string(obom),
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

	instanceVars := func(uuid, uri string, revision float64, namespace, stateType string) map[string]interface{} {
		return map[string]interface{}{"instanceUuid": uuid, "instanceUri": uri, "revision": revision, "namespace": namespace, "stateType": stateType}
	}
	for _, run := range []struct {
		name      string
		opts      CheckImagesOptions
		source    string
		operation string
		variables map[string]interface{}
	}{
		{"instance with every option", CheckImagesOptions{Instance: "11111111-1111-1111-1111-111111111111", Revision: "7", StateType: "ACTUAL", Namespace: "shop"},
			"INSTANCE", rearm.GetInstanceRevisionCycloneDxExportProg_Operation, instanceVars("11111111-1111-1111-1111-111111111111", "", 7, "shop", "ACTUAL")},
		{"instance uri only", CheckImagesOptions{InstanceURI: "https://app.example.com/x"},
			"INSTANCE", rearm.GetInstanceRevisionCycloneDxExportProg_Operation, instanceVars("", "https://app.example.com/x", -1, "", "PLAN")},
		{"instance key", CheckImagesOptions{ApiKeyId: "INSTANCE__abc", Namespace: "shop"},
			"KEY_INSTANCE", rearm.GetInstanceRevisionCycloneDxExportProg_Operation, instanceVars("", "", -1, "shop", "PLAN")},
		{"cluster key", CheckImagesOptions{ApiKeyId: "CLUSTER__abc", Revision: "3"},
			"KEY_INSTANCE", rearm.GetInstanceRevisionCycloneDxExportProg_Operation, instanceVars("", "", 3, "", "PLAN")},
		{"an instance beats a cluster key", CheckImagesOptions{ApiKeyId: "CLUSTER__abc", Instance: "22222222-2222-2222-2222-222222222222"},
			"INSTANCE", rearm.GetInstanceRevisionCycloneDxExportProg_Operation, instanceVars("22222222-2222-2222-2222-222222222222", "", -1, "", "PLAN")},
		{"product version", CheckImagesOptions{Product: "shop", Version: "3.1.0"},
			"PRODUCT", rearm.GetReleaseByReleaseVersionProgrammatic_Operation, map[string]interface{}{"version": "3.1.0", "componentId": "shop"}},
		{"product env", CheckImagesOptions{Product: "shop", Environment: "production"},
			"PRODUCT", rearm.GetLatestReleaseProgrammaticCdx_Operation, map[string]interface{}{"GetLatestReleaseInput": map[string]interface{}{
				"component": "shop", "approvedEnvironment": "PRODUCTION", "lifecycle": "ASSEMBLED"}}},
	} {
		mu.Lock()
		requests = nil
		mu.Unlock()
		opts := run.opts
		opts.Rendered, opts.Format = "../tests/checkimages/pass.yaml", CheckImagesFormatJSON
		var stdout, stderr bytes.Buffer
		code := RunCheckImages(opts, bytes.NewReader(nil), &stdout, &stderr)
		if code != 0 || stderr.String() != "" || !strings.Contains(stdout.String(), `"result":"PASSED","listSource":"`+run.source+`",`) {
			t.Fatalf("%s: got %d %q %q", run.name, code, stdout.String(), stderr.String())
		}
		mu.Lock()
		got := append([]request(nil), requests...)
		mu.Unlock()
		if len(got) != 1 {
			t.Fatalf("%s: want one request, got %d", run.name, len(got))
		}
		if got[0].Query != run.operation {
			t.Fatalf("%s: the operation asked is %q", run.name, got[0].Query)
		}
		if !reflect.DeepEqual(got[0].Variables, run.variables) {
			t.Fatalf("%s: variables %v, want %v", run.name, got[0].Variables, run.variables)
		}
	}

	// a key that is no instance or cluster key names no source, and nothing is asked
	for _, key := range []string{"OTHER__abc", "CLUSTER_abc", "INSTANCE_abc", "xCLUSTER__abc", "xINSTANCE__abc", "cluster__abc"} {
		mu.Lock()
		requests = nil
		mu.Unlock()
		var stdout, stderr bytes.Buffer
		code := RunCheckImages(CheckImagesOptions{Rendered: "../tests/checkimages/pass.yaml", Format: CheckImagesFormatJSON, ApiKeyId: key}, bytes.NewReader(nil), &stdout, &stderr)
		want := "Error: no source of the image list: give --tagsource, --product, --instance or --instanceuri, or use an instance or cluster API key\n"
		if code != 2 || stdout.String() != "" || stderr.String() != want || len(requests) != 0 {
			t.Fatalf("key %q: got %d %q %q and %d requests", key, code, stdout.String(), stderr.String(), len(requests))
		}
	}
}
