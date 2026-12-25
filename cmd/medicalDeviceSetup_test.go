package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/relizaio/rearm-client-go/catalog"
)

// Medical device setup as code (task FDAW-505; design FDAW-158 architecture round 9, 3.5 and tests 4.3).
// Each case runs the real command through Execute in a child of the test binary, against a stand-in
// server that answers by operation name and keeps every request, so a case can say what was sent and
// that nothing was sent.

const mdsChildURL = "FDAW505_TEST_CHILD_URL"
const mdsChildArgs = "FDAW505_TEST_CHILD_ARGS"

// TestMedicalDeviceSetupChild is the child process of the cases below; it does nothing otherwise.
func TestMedicalDeviceSetupChild(t *testing.T) {
	url := os.Getenv(mdsChildURL)
	if url == "" {
		t.Skip("runs only as the child of a medical device setup test")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv(mdsChildArgs)), &args); err != nil {
		os.Exit(91)
	}
	c, err := rearm.New(url, "id", "secret", rearm.WithoutTokenExchange())
	if err != nil {
		os.Exit(90)
	}
	apiClient = c
	rootCmd.SetArgs(args)
	Execute()
	os.Exit(0)
}

type mdsRequest struct {
	OperationName string          `json:"operationName"`
	Variables     json.RawMessage `json:"variables"`
}

// mdsServer answers each operation with its body (a GraphQL error naming the operation when it has
// none) and keeps every request.
type mdsServer struct {
	mu       sync.Mutex
	requests []mdsRequest
	url      string
}

func newMdsServer(t *testing.T, answers map[string]string) *mdsServer {
	t.Helper()
	s := &mdsServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req mdsRequest
		_ = json.Unmarshal(raw, &req)
		s.mu.Lock()
		s.requests = append(s.requests, req)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		body, ok := answers[req.OperationName]
		if !ok {
			body = `{"errors":[{"message":"unexpected operation ` + req.OperationName + `"}],"data":null}`
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *mdsServer) ops() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.requests))
	for _, r := range s.requests {
		out = append(out, r.OperationName)
	}
	return out
}

// variables returns the variables of the only request of the operation, decoded.
func (s *mdsServer) variables(t *testing.T, op string) map[string]any {
	t.Helper()
	raw := s.rawVariables(t, op)
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (s *mdsServer) rawVariables(t *testing.T, op string) json.RawMessage {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []json.RawMessage
	for _, r := range s.requests {
		if r.OperationName == op {
			found = append(found, r.Variables)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d %s requests, want 1 (all: %d)", len(found), op, len(s.requests))
	}
	return found[0]
}

// runMds runs the CLI with args in a child against url, with a fresh HOME and no REARM_ variable, and
// returns its status, standard output and standard error.
func runMds(t *testing.T, url string, args ...string) (int, string, string) {
	t.Helper()
	enc, _ := json.Marshal(args)
	child := exec.Command(os.Args[0], "-test.run=^TestMedicalDeviceSetupChild$")
	env := []string{mdsChildURL + "=" + url, mdsChildArgs + "=" + string(enc), "HOME=" + t.TempDir()}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "REARM_") || strings.HasPrefix(kv, "HOME=") || strings.HasPrefix(kv, "FDAW505_") {
			continue
		}
		env = append(env, kv)
	}
	child.Env = env
	var stdout, stderr strings.Builder
	child.Stdout, child.Stderr = &stdout, &stderr
	err := child.Run()
	status := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("the child did not run: %v", err)
		}
		status = ee.ExitCode()
	}
	return status, stdout.String(), stderr.String()
}

// jsonAt reads a nested member of decoded JSON, by keys and list indexes.
func jsonAt(v any, keys ...any) any {
	for _, k := range keys {
		switch key := k.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[key]
		case int:
			l, _ := v.([]any)
			if key >= len(l) {
				return nil
			}
			v = l[key]
		}
	}
	return v
}

func applyAnswer(errors int, action string) string {
	return `{"data":{"applyCatalogProgrammatic":{"kind":"CATALOG","dryRun":false,"specHash":"h","created":0,` +
		`"updated":1,"unchanged":0,"archived":0,"errors":` + string(rune('0'+errors)) + `,"changes":[{"kind":"CATALOG",` +
		`"name":"Infusion Pump","action":"` + action + `","fields":["medicalDevice.gudidDefaults"],"message":null,"warnings":[]}]}}}`
}

const catalogFileWithBlock = `kind: CATALOG
version: 1
components:
  - name: Infusion Pump
    type: PRODUCT
    deviceClass: MEDICAL_UNTRACKED
    medicalDevice:
      issuingAgency: GS1
      udiBearing: true
      gudidDefaults: { brandName: Acme Pump, companyName: Acme Medical, gmdnCode: "12345" }
      deviceSupportWindow: { eos: "2034-12-31", eol: "2031-06-30" }
      fdaPremarket: ENABLED
`

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// 4.3: catalog apply sends the parsed spec and exits 1 when the result holds an error.
func TestCatalogApplySendsTheParsedSpecAndExitsOneOnErrors(t *testing.T) {
	file := writeTemp(t, "catalog.yaml", catalogFileWithBlock)
	parsed, err := catalog.Parse([]byte(catalogFileWithBlock))
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal(&parsed.(*catalog.CatalogFile).CatalogSpecInput)
	var want any
	_ = json.Unmarshal(wantJSON, &want)

	for _, c := range []struct {
		errors int
		status int
	}{{0, 0}, {1, 1}} {
		s := newMdsServer(t, map[string]string{"ApplyCatalog": applyAnswer(c.errors, "UPDATE")})
		status, stdout, stderr := runMds(t, s.url, "catalog", "apply", "-f", file, "--no-source")
		if status != c.status {
			t.Errorf("errors %d: status %d, want %d\nstdout %q\nstderr %q", c.errors, status, c.status, stdout, stderr)
		}
		v := s.variables(t, "ApplyCatalog")
		if !reflect.DeepEqual(v["spec"], want) {
			t.Errorf("the spec sent is not the parsed file:\n got %v\nwant %v", v["spec"], want)
		}
		if got := jsonAt(v, "spec", "components", 0, "medicalDevice", "gudidDefaults", "gmdnCode"); got != "12345" {
			t.Errorf("gmdnCode sent %v", got)
		}
		if v["dryRun"] != false {
			t.Errorf("dryRun %v", v["dryRun"])
		}
		if !strings.Contains(stdout, "CATALOG (applied): 0 to create, 1 to update") {
			t.Errorf("stdout %q", stdout)
		}
	}
}

// 4.3: a file with an unknown key exits 1 and sends nothing.
func TestCatalogApplyRefusesAnUnknownKeyAndSendsNothing(t *testing.T) {
	file := writeTemp(t, "catalog.yaml", strings.Replace(catalogFileWithBlock, "issuingAgency:", "issuingAgncy:", 1))
	s := newMdsServer(t, map[string]string{"ApplyCatalog": applyAnswer(0, "UPDATE")})
	status, stdout, stderr := runMds(t, s.url, "catalog", "apply", "-f", file, "--no-source")
	if status != 1 {
		t.Errorf("status %d, want 1", status)
	}
	if !strings.Contains(stderr, `unknown field "issuingAgncy"`) {
		t.Errorf("stderr %q does not name the key", stderr)
	}
	if stdout != "" {
		t.Errorf("stdout %q", stdout)
	}
	if ops := s.ops(); len(ops) != 0 {
		t.Errorf("requests sent: %v", ops)
	}
}

// A board file given to catalog apply is refused before anything is sent.
func TestCatalogApplyRefusesAnotherKind(t *testing.T) {
	file := writeTemp(t, "board.yaml", "kind: BOARD\nname: p\n")
	s := newMdsServer(t, nil)
	status, _, stderr := runMds(t, s.url, "catalog", "apply", "-f", file, "--no-source")
	if status != 1 || !strings.Contains(stderr, "is a board file") || len(s.ops()) != 0 {
		t.Errorf("status %d stderr %q requests %v", status, stderr, s.ops())
	}
}

const exportWithBlock = `{"data":{"exportCatalogProgrammatic":{"kind":"CATALOG","version":1,"authoritative":false,"components":[{"name":"Infusion Pump","type":"PRODUCT","versionSchema":"semver","deviceClass":"MEDICAL_UNTRACKED","medicalDevice":{"issuingAgency":"GS1","udiBearing":true,"gudidDefaults":{"brandName":"Acme Pump","companyName":"Acme Medical","gmdnCode":"12345"},"deviceSupportWindow":{"eos":"2034-12-31","eol":"2031-06-30"},"fdaPremarket":"ENABLED","sbomRecipe":null}}]}}}`

// catalog export writes the medicalDevice block and asks for the components named.
func TestCatalogExportWritesTheMedicalDeviceBlock(t *testing.T) {
	s := newMdsServer(t, map[string]string{"ExportCatalog": exportWithBlock})
	status, stdout, stderr := runMds(t, s.url, "catalog", "export", "--component", "Infusion Pump")
	if status != 0 {
		t.Fatalf("status %d stderr %q", status, stderr)
	}
	for _, want := range []string{"kind: CATALOG", "medicalDevice:", "issuingAgency: GS1", "gmdnCode: \"12345\"", "fdaPremarket: ENABLED", "eos: \"2034-12-31\""} {
		if !strings.Contains(stdout, want) {
			t.Errorf("export lacks %q:\n%s", want, stdout)
		}
	}
	if got := jsonAt(s.variables(t, "ExportCatalog"), "components"); !reflect.DeepEqual(got, []any{"Infusion Pump"}) {
		t.Errorf("components asked %v", got)
	}
	// the written file is a CATALOG file the strict decode accepts
	if _, err := catalog.Parse([]byte(stdout)); err != nil {
		t.Errorf("the export does not parse strictly: %v", err)
	}
}

// 4.3: medicaldevice set --gmdn-code X sends the exported agency, UDI, brand and company unchanged and
// the new GMDN, and the exported FDA part again; the window is left alone.
func TestMedicalDeviceSetGmdnCodeKeepsTheExportedProfile(t *testing.T) {
	s := newMdsServer(t, map[string]string{"ExportCatalog": exportWithBlock, "ApplyCatalog": applyAnswer(0, "UPDATE")})
	status, stdout, stderr := runMds(t, s.url, "medicaldevice", "set", "--component", "Infusion Pump", "--gmdn-code", "99999")
	if status != 0 {
		t.Fatalf("status %d\nstdout %q\nstderr %q", status, stdout, stderr)
	}
	if ops := s.ops(); !reflect.DeepEqual(ops, []string{"ExportCatalog", "ApplyCatalog"}) {
		t.Errorf("operations %v, want export then apply", ops)
	}
	v := s.variables(t, "ApplyCatalog")
	if jsonAt(v, "spec", "authoritative") != false || len(jsonAt(v, "spec", "components").([]any)) != 1 {
		t.Errorf("not a one-entry, non-authoritative spec: %v", v["spec"])
	}
	e := jsonAt(v, "spec", "components", 0)
	if jsonAt(e, "name") != "Infusion Pump" || jsonAt(e, "type") != "PRODUCT" {
		t.Errorf("entry %v", e)
	}
	md := jsonAt(e, "medicalDevice")
	want := map[string]any{
		"issuingAgency": "GS1", "udiBearing": true,
		"gudidDefaults": map[string]any{"brandName": "Acme Pump", "companyName": "Acme Medical", "gmdnCode": "99999"},
		"fdaPremarket":  "ENABLED", "sbomRecipe": nil, "clearDeviceSupportWindow": nil,
	}
	if !reflect.DeepEqual(md, want) {
		t.Errorf("medicalDevice sent\n got %v\nwant %v", md, want)
	}
	if jsonAt(e, "deviceClass") != nil {
		t.Errorf("deviceClass sent without --device-class: %v", jsonAt(e, "deviceClass"))
	}
}

// A NONE component has no block in the export: the profile is declared from the flags alone, and
// --device-class goes on the entry.
func TestMedicalDeviceSetOnANonDeviceDeclaresTheFlagsOnly(t *testing.T) {
	export := `{"data":{"exportCatalogProgrammatic":{"kind":"CATALOG","version":1,"components":[{"name":"Infusion Pump","type":"COMPONENT","deviceClass":"NONE"}]}}}`
	s := newMdsServer(t, map[string]string{"ExportCatalog": export, "ApplyCatalog": applyAnswer(0, "UPDATE")})
	status, _, stderr := runMds(t, s.url, "medicaldevice", "set", "--component", "Infusion Pump",
		"--device-class", "medical_untracked", "--gmdn-code", "1", "--end-of-support", "2030-01-01", "--dry-run")
	if status != 0 {
		t.Fatalf("status %d stderr %q", status, stderr)
	}
	v := s.variables(t, "ApplyCatalog")
	e := jsonAt(v, "spec", "components", 0)
	if jsonAt(e, "deviceClass") != "MEDICAL_UNTRACKED" || jsonAt(e, "type") != "COMPONENT" || v["dryRun"] != true {
		t.Errorf("entry %v dryRun %v", e, v["dryRun"])
	}
	want := map[string]any{
		"issuingAgency": nil, "udiBearing": nil,
		"gudidDefaults":       map[string]any{"brandName": nil, "companyName": nil, "gmdnCode": "1"},
		"deviceSupportWindow": map[string]any{"eos": "2030-01-01", "eol": nil},
		"fdaPremarket":        nil, "sbomRecipe": nil, "clearDeviceSupportWindow": nil,
	}
	if md := jsonAt(e, "medicalDevice"); !reflect.DeepEqual(md, want) {
		t.Errorf("medicalDevice sent\n got %v\nwant %v", md, want)
	}
}

// --device-class alone sends no medicalDevice block.
func TestMedicalDeviceSetDeviceClassAloneSendsNoBlock(t *testing.T) {
	s := newMdsServer(t, map[string]string{"ExportCatalog": exportWithBlock, "ApplyCatalog": applyAnswer(0, "UPDATE")})
	status, _, stderr := runMds(t, s.url, "medicaldevice", "set", "--component", "Infusion Pump", "--device-class", "MEDICAL_TRACKED")
	if status != 0 {
		t.Fatalf("status %d stderr %q", status, stderr)
	}
	e := jsonAt(s.variables(t, "ApplyCatalog"), "spec", "components", 0)
	if _, has := e.(map[string]any)["medicalDevice"]; has || jsonAt(e, "deviceClass") != "MEDICAL_TRACKED" {
		t.Errorf("entry %v", e)
	}
}

// 4.3: no component and no --type: the 3.5 error and no apply; with --type the entry creates it.
func TestMedicalDeviceSetMissingComponent(t *testing.T) {
	empty := `{"data":{"exportCatalogProgrammatic":{"kind":"CATALOG","version":1,"components":[]}}}`
	notFound := `{"errors":[{"message":"Component not found: Infusion Pump","extensions":{"classification":"NOT_FOUND"}}],"data":null}`
	for name, export := range map[string]string{"empty export": empty, "NOT_FOUND": notFound} {
		t.Run(name, func(t *testing.T) {
			s := newMdsServer(t, map[string]string{"ExportCatalog": export, "ApplyCatalog": applyAnswer(0, "CREATE")})
			status, stdout, stderr := runMds(t, s.url, "medicaldevice", "set", "--component", "Infusion Pump", "--gmdn-code", "1")
			if status != 1 {
				t.Errorf("status %d, want 1", status)
			}
			if want := "Error: component Infusion Pump not found; pass --type COMPONENT or PRODUCT to create it\n"; stderr != want {
				t.Errorf("stderr %q, want %q", stderr, want)
			}
			if stdout != "" {
				t.Errorf("stdout %q", stdout)
			}
			if ops := s.ops(); !reflect.DeepEqual(ops, []string{"ExportCatalog"}) {
				t.Errorf("operations %v, want the export only", ops)
			}

			s = newMdsServer(t, map[string]string{"ExportCatalog": export, "ApplyCatalog": applyAnswer(0, "CREATE")})
			status, _, stderr = runMds(t, s.url, "medicaldevice", "set", "--component", "Infusion Pump", "--type", "product",
				"--device-class", "MEDICAL_UNTRACKED", "--issuing-agency", "GS1")
			if status != 0 {
				t.Fatalf("with --type: status %d stderr %q", status, stderr)
			}
			e := jsonAt(s.variables(t, "ApplyCatalog"), "spec", "components", 0)
			if jsonAt(e, "type") != "PRODUCT" || jsonAt(e, "medicalDevice", "issuingAgency") != "GS1" {
				t.Errorf("entry %v", e)
			}
		})
	}
}

// Enum flags of medicaldevice set are checked before anything is sent.
func TestMedicalDeviceSetChecksEnumsLocally(t *testing.T) {
	for _, c := range [][]string{
		{"--issuing-agency", "FOO", "Error: --issuing-agency must be one of GS1, HIBCC, ICCBBA\n"},
		{"--fda-premarket", "YES", "Error: --fda-premarket must be one of ENABLED, DISABLED\n"},
		{"--device-class", "X", "Error: --device-class must be one of NONE, MEDICAL_UNTRACKED, MEDICAL_TRACKED\n"},
		{"--type", "THING", "Error: --type must be one of COMPONENT, PRODUCT\n"},
	} {
		s := newMdsServer(t, map[string]string{"ExportCatalog": exportWithBlock})
		status, _, stderr := runMds(t, s.url, "medicaldevice", "set", "--component", "Infusion Pump", c[0], c[1])
		if status != 1 || stderr != c[2] || len(s.ops()) != 0 {
			t.Errorf("%s %s: status %d stderr %q requests %v", c[0], c[1], status, stderr, s.ops())
		}
	}
}

// 4.3: spec schema --kind CATALOG prints the embedded bytes.
func TestSpecSchemaPrintsTheEmbeddedCatalogSchema(t *testing.T) {
	want, ok := catalog.Schema(rearm.DeclarativeKindCatalog)
	if !ok || len(want) == 0 {
		t.Fatal("client-go embeds no CATALOG schema")
	}
	s := newMdsServer(t, nil)
	status, stdout, stderr := runMds(t, s.url, "spec", "schema", "--kind", "CATALOG")
	if status != 0 || stdout != string(want) {
		t.Errorf("status %d stderr %q; stdout is %d bytes, the embedded schema %d", status, stderr, len(stdout), len(want))
	}
	if !strings.Contains(stdout, "https://docs.rearmhq.com/schemas/declarative/catalog.v1.schema.json") {
		t.Errorf("the schema does not carry its $id")
	}
	status, stdout, stderr = runMds(t, s.url, "spec", "schema", "--kind", "BOARD")
	if status != 1 || stdout != "" || stderr != "Error: no schema is published for kind BOARD; only CATALOG has one\n" {
		t.Errorf("BOARD: status %d stdout %q stderr %q", status, stdout, stderr)
	}
	if len(s.ops()) != 0 {
		t.Errorf("requests sent: %v", s.ops())
	}
}

// 4.3: addrelease --gudid-record with an unknown key exits 1 before any request; a wrong type too.
func TestAddReleaseGudidRecordIsDecodedStrictly(t *testing.T) {
	for _, rec := range []string{`{"brandNme":"x"}`, `{"sterile":"yes"}`, `{"brandName":"x"} {}`} {
		s := newMdsServer(t, nil)
		status, stdout, _ := runMds(t, s.url, "addrelease", "--branch", "main", "--version", "1.0.0", "--component", "c1", "--gudid-record", rec)
		if status != 1 || !strings.HasPrefix(stdout, "Error parsing --gudid-record JSON: ") {
			t.Errorf("%s: status %d stdout %q", rec, status, stdout)
		}
		if ops := s.ops(); len(ops) != 0 {
			t.Errorf("%s: requests sent: %v", rec, ops)
		}
	}
	if !strings.Contains(func() string { _, err := gudidRecordInput(`{"brandNme":"x"}`); return err.Error() }(), `unknown field "brandNme"`) {
		t.Error("the error does not name the key")
	}
	got, err := gudidRecordInput(`{"brandName":"B","sterile":true}`)
	if err != nil || !reflect.DeepEqual(got, map[string]interface{}{"brandName": "B", "sterile": true}) {
		t.Errorf("a valid record: %v %v", got, err)
	}
}

const createAnswer = `{"data":{"createComponentProgrammatic":{"uuid":"u1"},"createComponentInPerspectiveProgrammatic":{"uuid":"u1"}}}`

// 4.3: createcomponent with the medical flags sends deviceClass and medicalProfile, with and without
// --perspective.
func TestCreateComponentSendsTheMedicalFlags(t *testing.T) {
	flags := []string{"--device-class", "MEDICAL_UNTRACKED", "--issuing-agency", "GS1", "--udi-bearing=true",
		"--brand-name", "B", "--company-name", "C", "--gmdn-code", "1"}
	wantProfile := map[string]any{"issuingAgency": "GS1", "udiBearing": true,
		"gudidDefaults": map[string]any{"brandName": "B", "companyName": "C", "gmdnCode": "1"}}
	for _, c := range []struct {
		extra []string
		op    string
	}{
		{nil, "CreateComponentProgrammatic"},
		{[]string{"--perspective", "4b272da8-2fea-4f13-a6a4-8e6e746c6e86"}, "CreateComponentInPerspectiveProgrammatic"},
	} {
		s := newMdsServer(t, map[string]string{"CreateComponentProgrammatic": createAnswer, "CreateComponentInPerspectiveProgrammatic": createAnswer})
		args := append(append([]string{"createcomponent", "--name", "pump", "--type", "product"}, flags...), c.extra...)
		status, stdout, stderr := runMds(t, s.url, args...)
		if status != 0 {
			t.Fatalf("%s: status %d stdout %q stderr %q", c.op, status, stdout, stderr)
		}
		v := s.variables(t, c.op)
		in := jsonAt(v, "CreateComponentInput")
		if jsonAt(in, "deviceClass") != "MEDICAL_UNTRACKED" || !reflect.DeepEqual(jsonAt(in, "medicalProfile"), wantProfile) {
			t.Errorf("%s: body %v", c.op, in)
		}
		if c.extra != nil && v["perspectiveUuid"] != "4b272da8-2fea-4f13-a6a4-8e6e746c6e86" {
			t.Errorf("perspective %v", v["perspectiveUuid"])
		}
	}
}

// 4.3: --issuing-agency FOO, and --brand-name B without --device-class, exit 1 and send nothing.
func TestCreateComponentRefusesBadMedicalFlagsLocally(t *testing.T) {
	for _, c := range []struct {
		flags []string
		want  string
	}{
		{[]string{"--device-class", "MEDICAL_UNTRACKED", "--issuing-agency", "FOO"}, "Error: --issuing-agency must be one of GS1, HIBCC, ICCBBA\n"},
		{[]string{"--brand-name", "B"}, "Error: the medical flags need --device-class MEDICAL_UNTRACKED or MEDICAL_TRACKED\n"},
		{[]string{"--device-class", "NONE", "--udi-bearing=false"}, "Error: the medical flags need --device-class MEDICAL_UNTRACKED or MEDICAL_TRACKED\n"},
		{[]string{"--device-class", "MEDICAL"}, "Error: --device-class must be one of NONE, MEDICAL_UNTRACKED, MEDICAL_TRACKED\n"},
	} {
		s := newMdsServer(t, map[string]string{"CreateComponentProgrammatic": createAnswer})
		args := append([]string{"createcomponent", "--name", "pump", "--type", "component"}, c.flags...)
		status, stdout, stderr := runMds(t, s.url, args...)
		if status != 1 || stderr != c.want || stdout != "" {
			t.Errorf("%v: status %d stdout %q stderr %q", c.flags, status, stdout, stderr)
		}
		if ops := s.ops(); len(ops) != 0 {
			t.Errorf("%v: requests sent: %v", c.flags, ops)
		}
	}
}

// 4.3: without any medical flag the createcomponent body is byte-identical to today's.
func TestCreateComponentWithoutMedicalFlagsIsUnchanged(t *testing.T) {
	s := newMdsServer(t, map[string]string{"CreateComponentProgrammatic": createAnswer})
	status, stdout, stderr := runMds(t, s.url, "createcomponent", "--name", "pump", "--type", "component", "--vcsuri", "github.com/acme/pump")
	if status != 0 {
		t.Fatalf("status %d stderr %q", status, stderr)
	}
	want := `{"CreateComponentInput":{"defaultBranch":"MAIN","featureBranchVersioning":"Branch.Micro","includeApi":false,"name":"pump","type":"COMPONENT","vcsRepository":{"uri":"github.com/acme/pump"},"versionSchema":"semver"}}`
	if got := string(s.rawVariables(t, "CreateComponentProgrammatic")); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	if strings.TrimSpace(stdout) != `{"uuid":"u1"}` {
		t.Errorf("stdout %q", stdout)
	}
	// --device-class alone adds deviceClass and no profile
	s = newMdsServer(t, map[string]string{"CreateComponentProgrammatic": createAnswer})
	if status, _, stderr := runMds(t, s.url, "createcomponent", "--name", "pump", "--type", "component", "--device-class", "NONE"); status != 0 {
		t.Fatalf("status %d stderr %q", status, stderr)
	}
	in := jsonAt(s.variables(t, "CreateComponentProgrammatic"), "CreateComponentInput").(map[string]any)
	if _, has := in["medicalProfile"]; has || in["deviceClass"] != "NONE" {
		t.Errorf("body %v", in)
	}
}
