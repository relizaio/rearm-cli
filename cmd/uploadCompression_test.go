package cmd

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
)

// Compressed uploads in the CLI (task TPF-284; design TPF-281 3.7 D10 and 3.9, tests T-1481 to
// T-1484). Each case runs the real Execute in a child of the test binary, with no REARM_ variable but
// the credentials, a fresh HOME and an empty config file, against a stand-in server that serves the
// public schema, the token exchange and the GraphQL endpoint, and keeps every multipart part as it
// arrived.

const compressionChildEnv = "UPLOAD_COMPRESSION_TEST_CHILD"

// TestUploadCompressionChild is the child process of the compressed upload tests; it does nothing
// otherwise.
func TestUploadCompressionChild(t *testing.T) {
	raw := os.Getenv(compressionChildEnv)
	if raw == "" {
		t.Skip("runs only as the child of a compressed upload test")
	}
	var args []string
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		os.Exit(90)
	}
	// the client is built by rearmClient from the flags, as in a real run
	apiClient = nil
	rootCmd.SetArgs(args)
	Execute()
	os.Exit(0)
}

// The schemas the stand-in server serves: with the field and the enum, and without them.
const (
	supportingSchema = "scalar Upload\nenum UploadCompression {\n  NONE\n  GZIP\n}\ninput ArtifactInput {\n  file: Upload\n  fileCompression: UploadCompression\n}\n"
	olderSchema      = "scalar Upload\ninput ArtifactInput {\n  file: Upload\n}\n"
)

// sentPart is one file part as the server received it.
type sentPart struct {
	name, filename, contentType string
	body                        []byte
}

// sentRequest is one request to the GraphQL endpoint.
type sentRequest struct {
	multipart     bool
	operationName string
	query         string
	variables     json.RawMessage
	operations    string
	mapPart       string
	parts         []sentPart
	contentLength int64
}

func (r sentRequest) recorded() recordedRequest {
	return recordedRequest{OperationName: r.operationName, Query: r.query, Variables: r.variables}
}

// compressionServer is the stand-in server.
type compressionServer struct {
	t           *testing.T
	schema      string
	answer      func(r sentRequest) (int, string)
	mu          sync.Mutex
	schemaReads int
	requests    []sentRequest
	bodies      []string
	srv         *httptest.Server
}

func newCompressionServer(t *testing.T, schema string, answer func(r sentRequest) (int, string)) *compressionServer {
	t.Helper()
	s := &compressionServer{t: t, schema: schema, answer: answer}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *compressionServer) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case rearm.SchemaPath:
		s.mu.Lock()
		s.schemaReads++
		s.mu.Unlock()
		if r.Header.Get("Authorization") != "" {
			s.t.Errorf("the schema read carries a credential")
		}
		w.Header().Set("Content-Type", "application/graphql+sdl")
		_, _ = io.WriteString(w, s.schema)
		return
	case rearm.TokenPath:
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"t-1","token_type":"Bearer","expires_in":3600}`)
		return
	case rearm.ProgrammaticPath:
	default:
		http.NotFound(w, r)
		return
	}
	rec := sentRequest{contentLength: r.ContentLength}
	var ops struct {
		OperationName string          `json:"operationName"`
		Query         string          `json:"query"`
		Variables     json.RawMessage `json:"variables"`
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "multipart/form-data" {
		rec.multipart = true
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			body, _ := io.ReadAll(p)
			switch p.FormName() {
			case "operations":
				rec.operations = string(body)
			case "map":
				rec.mapPart = string(body)
			default:
				rec.parts = append(rec.parts, sentPart{name: p.FormName(), filename: p.FileName(), contentType: p.Header.Get("Content-Type"), body: body})
			}
		}
		_ = json.Unmarshal([]byte(rec.operations), &ops)
	} else {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &ops)
	}
	rec.operationName, rec.query, rec.variables = ops.OperationName, ops.Query, ops.Variables
	status, body := s.answer(rec)
	s.mu.Lock()
	s.requests = append(s.requests, rec)
	s.bodies = append(s.bodies, body)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// uploads are the multipart requests the server received.
func (s *compressionServer) uploads() []sentRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []sentRequest
	for _, r := range s.requests {
		if r.multipart {
			out = append(out, r)
		}
	}
	return out
}

func (s *compressionServer) reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.schemaReads
}

func (s *compressionServer) requestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// genericAnswer answers every upload with a release under the operation's root field.
func genericAnswer(r sentRequest) (int, string) {
	return 200, dataBody(map[string]any{rootFieldOf(r.query): map[string]any{"uuid": "x-1"}})
}

// runCompressionChild runs the CLI with args in a child process against url. An empty config file is
// passed unless args name one; env is added to the child's environment.
func runCompressionChild(t *testing.T, url string, args []string, env ...string) childResult {
	t.Helper()
	hasConfig := false
	for _, a := range args {
		if a == "--config" {
			hasConfig = true
		}
	}
	if !hasConfig {
		cfg := filepath.Join(t.TempDir(), "rearm.yaml")
		if err := os.WriteFile(cfg, []byte("# no settings\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(append([]string{}, args...), "--config", cfg)
	}
	spec, _ := json.Marshal(args)
	var childEnv []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "REARM_") || strings.HasPrefix(kv, "rearm_") || strings.HasPrefix(kv, "HOME=") ||
			strings.HasPrefix(kv, "ACTIONS_ID_TOKEN_") || strings.HasPrefix(kv, "LC_ALL=") || strings.HasPrefix(kv, compressionChildEnv+"=") {
			continue
		}
		childEnv = append(childEnv, kv)
	}
	childEnv = append(childEnv, "HOME="+t.TempDir(), "LC_ALL=C", "REARM_URI="+url, "REARM_APIKEYID=FREEFORM__o__ord__1",
		"REARM_APIKEY=secret", "REARM_NO_TOKEN_CACHE=true", compressionChildEnv+"="+string(spec))
	childEnv = append(childEnv, env...)
	child := exec.Command(os.Args[0], "-test.run=^TestUploadCompressionChild$")
	child.Env = childEnv
	var stdout, stderr strings.Builder
	child.Stdout, child.Stderr = &stdout, &stderr
	err := child.Run()
	res := childResult{stdout: stdout.String(), stderr: stderr.String()}
	if ee, ok := err.(*exec.ExitError); ok {
		res.exit = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("child did not run: %v", err)
	}
	if res.exit >= 90 {
		t.Fatalf("the test child failed to start: %s", res)
	}
	return res
}

// textDoc is a compressible JSON document of exactly n bytes.
func textDoc(n int) []byte {
	const filler = "lorem ipsum dolor sit amet, consectetur adipiscing elit "
	mid := strings.Repeat(filler, n/len(filler)+1)[:n-10]
	return []byte(`{"pad":"` + mid + `"}`)
}

// binaryDoc is n bytes of random data after the PNG signature.
func binaryDoc(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(1)).Read(b)
	copy(b, "\x89PNG\r\n\x1a\n")
	return b
}

func writeDoc(t *testing.T, dir, name string, body []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// decodeVars decodes a request's variables with numbers kept as written.
func decodeVars(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("variables %s: %v", raw, err)
	}
	return v
}

// holderAt is the object of the variables that holds the last segment of a map path.
func holderAt(t *testing.T, vars any, path string) map[string]any {
	t.Helper()
	segs := strings.Split(path, ".")
	var node any = vars
	for _, s := range segs[1 : len(segs)-1] {
		switch n := node.(type) {
		case map[string]any:
			node = n[s]
		case []any:
			i, _ := strconv.Atoi(s)
			node = n[i]
		}
	}
	h, ok := node.(map[string]any)
	if !ok {
		t.Fatalf("no object at %s", path)
	}
	return h
}

// withoutMarker removes every fileCompression key.
func withoutMarker(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, c := range x {
			if k != "fileCompression" {
				out[k] = withoutMarker(c)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, c := range x {
			out[i] = withoutMarker(c)
		}
		return out
	}
	return v
}

// withoutNonce blanks the value of the import check tag, which is new on every run.
func withoutNonce(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if x["key"] == importCheckTagKey {
			x["value"] = ""
		}
		for _, c := range x {
			withoutNonce(c)
		}
	case []any:
		for _, c := range x {
			withoutNonce(c)
		}
	}
	return v
}

// gunzipOne unpacks a part that must be exactly one gzip member.
func gunzipOne(t *testing.T, b []byte) []byte {
	t.Helper()
	br := bytes.NewReader(b)
	zr, err := gzip.NewReader(br)
	if err != nil {
		t.Fatalf("the part is not gzip: %v", err)
	}
	zr.Multistream(false)
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("the part does not unpack: %v", err)
	}
	if br.Len() != 0 {
		t.Fatalf("%d bytes follow the gzip member", br.Len())
	}
	return out
}

// wantCompressed: the one file part of the upload is the gzip of want and its object has the marker.
func wantCompressed(t *testing.T, label string, r sentRequest, want []byte) {
	t.Helper()
	if len(r.parts) != 1 {
		t.Fatalf("%s: want one file part, got %d", label, len(r.parts))
	}
	if got := gunzipOne(t, r.parts[0].body); !bytes.Equal(got, want) {
		t.Fatalf("%s: the part unpacks to %d bytes, want the %d of the file", label, len(got), len(want))
	}
	var m map[string][]string
	if err := json.Unmarshal([]byte(r.mapPart), &m); err != nil || len(m[r.parts[0].name]) != 1 {
		t.Fatalf("%s: map %s", label, r.mapPart)
	}
	if h := holderAt(t, decodeVars(t, r.variables), m[r.parts[0].name][0]); h["fileCompression"] != "GZIP" {
		t.Fatalf("%s: the object of the file has no marker: %v", label, h)
	}
	if strings.Count(r.operations, "fileCompression") != 1 {
		t.Fatalf("%s: want the marker once: %s", label, r.operations)
	}
}

// wantRaw: no marker anywhere and every file part is the file itself.
func wantRaw(t *testing.T, label string, r sentRequest, want ...[]byte) {
	t.Helper()
	if strings.Contains(r.operations, "fileCompression") {
		t.Fatalf("%s: a raw request carries a marker: %s", label, r.operations)
	}
	if len(r.parts) != len(want) {
		t.Fatalf("%s: want %d file parts, got %d", label, len(want), len(r.parts))
	}
	for i, p := range r.parts {
		if !bytes.Equal(p.body, want[i]) {
			t.Fatalf("%s: part %d is not the file as it is", label, i)
		}
	}
}

// wantSameRequestButCompression: the two requests differ only in the marker and the part bytes.
func wantSameRequestButCompression(t *testing.T, label string, compressed, raw sentRequest) {
	t.Helper()
	if compressed.operationName != raw.operationName || compressed.query != raw.query || compressed.mapPart != raw.mapPart {
		t.Fatalf("%s: operation, query or map differ", label)
	}
	if !reflect.DeepEqual(withoutNonce(withoutMarker(decodeVars(t, compressed.variables))), withoutNonce(decodeVars(t, raw.variables))) {
		t.Fatalf("%s: the variables differ beyond the marker:\n%s\n%s", label, compressed.variables, raw.variables)
	}
	if len(compressed.parts) != len(raw.parts) {
		t.Fatalf("%s: part counts differ", label)
	}
	for i := range raw.parts {
		c, r := compressed.parts[i], raw.parts[i]
		if c.name != r.name || c.filename != r.filename || c.contentType != r.contentType {
			t.Fatalf("%s: part %d differs: %+v %+v", label, i, c, r)
		}
	}
}

// T-1481: the switch and its three spellings.
func TestUploadCompressionSwitch(t *testing.T) {
	dir := t.TempDir()
	doc := textDoc(300 * 1024)
	bom := writeDoc(t, dir, "bom.json", doc)
	args := addArtifactArgs("--artifacts", jsonArg(t, []any{art(bom, "BOM", "b")}))
	command := append([]string{"addartifact"}, args...)
	yamlConfig := func(value string) []string {
		p := filepath.Join(t.TempDir(), "rearm.yaml")
		if err := os.WriteFile(p, []byte("upload-compression: "+value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return []string{"--config", p}
	}
	for _, c := range []struct {
		name       string
		args       []string
		env        []string
		compressed bool
	}{
		{"absent", command, nil, true},
		{"auto", append(command, "--upload-compression", "auto"), nil, true},
		{"off", append(command, "--upload-compression", "off"), nil, false},
		{"REARM_UPLOAD_COMPRESSION=off", command, []string{"REARM_UPLOAD_COMPRESSION=off"}, false},
		{"config file key", append(command, yamlConfig("off")...), nil, false},
		{"the flag wins over the environment", append(command, "--upload-compression", "auto"), []string{"REARM_UPLOAD_COMPRESSION=off"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newCompressionServer(t, supportingSchema, genericAnswer)
			res := runCompressionChild(t, s.srv.URL, c.args, c.env...)
			wantExit(t, res, 0)
			ups := s.uploads()
			if len(ups) != 1 {
				t.Fatalf("want one upload, got %d: %s", len(ups), res)
			}
			if c.compressed {
				wantCompressed(t, c.name, ups[0], doc)
				if s.reads() != 1 {
					t.Fatalf("want one schema read, got %d", s.reads())
				}
				return
			}
			wantRaw(t, c.name, ups[0], doc)
			if s.reads() != 0 {
				t.Fatalf("off reads the schema %d times, want never", s.reads())
			}
		})
	}
	for _, c := range []struct {
		name string
		args []string
		env  []string
	}{
		{"--upload-compression gzip", append(command, "--upload-compression", "gzip"), nil},
		{"REARM_UPLOAD_COMPRESSION=gzip", command, []string{"REARM_UPLOAD_COMPRESSION=gzip"}},
		{"config file gzip", append(command, yamlConfig("gzip")...), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newCompressionServer(t, supportingSchema, genericAnswer)
			res := runCompressionChild(t, s.srv.URL, c.args, c.env...)
			if res.exit == 0 {
				t.Fatalf("an unknown value must fail: %s", res)
			}
			if !strings.Contains(res.stderr, `Error: invalid argument "gzip" for "--upload-compression" flag`) ||
				!strings.Contains(res.stderr, "must be auto or off") || !strings.Contains(res.stderr, "Usage:") {
				t.Fatalf("want the usage error naming auto and off: %s", res)
			}
			if res.stdout != "" {
				t.Fatalf("stdout must be empty: %s", res)
			}
			if s.requestCount() != 0 || s.reads() != 0 {
				t.Fatalf("nothing may be sent: %d requests, %d schema reads", s.requestCount(), s.reads())
			}
		})
	}
}

// passingVexSummary is an import result that passes the import check.
var passingVexSummary = sum("statementsTotal", 1, "proposalsCreated", 1, "proposalsAutoAccepted", 1, "proposalsAutoRejected", 0,
	"attestationsDeferred", 0, "statementsUnmatched", 0, "statementsErrored", 0, "statementsUnchanged", 0, "errorMessages", []any{},
	"demotions", []any{}, "overrideOutcome", "NONE")

// T-1482: every upload command compresses, and with off sends the request it always sent; stdout is
// the same both ways.
func TestEveryUploadCommandCompresses(t *testing.T) {
	dir := t.TempDir()
	doc := textDoc(300 * 1024)
	bom := writeDoc(t, dir, "bom.json", doc)
	vex := writeDoc(t, dir, "vex.json", doc)
	batch := filepath.Join(dir, "batch.json")
	b, _ := json.Marshal([]any{map[string]any{"component": "c", "branch": "main", "version": "1.0.0",
		"commits": []any{map[string]any{"commit": "abc", "commitMessage": "m", "artifacts": []any{art(bom, "BOM", "x")}}}}})
	if err := os.WriteFile(batch, b, 0o600); err != nil {
		t.Fatal(err)
	}
	importAnswer := func(r sentRequest) (int, string) {
		if r.operationName == rearm.ImportSummaryProbeOperationName {
			return answerProbe(t, r.recorded(), probeTypes{ImportSummary: currentSummaryFields})
		}
		a := fakeAnswer{summaries: map[string]any{"release/0": passingVexSummary}}
		return 200, dataBody(map[string]any{"addArtifactProgrammatic": a.build(t, r.recorded())})
	}
	for _, c := range []struct {
		name   string
		args   []string
		answer func(sentRequest) (int, string)
	}{
		{"addrelease", []string{"addrelease", "--branch", "main", "--version", "1.0.0", "--component", "c", "--releasearts", jsonArg(t, []any{art(bom, "BOM", "x")})}, genericAnswer},
		{"addreleases", []string{"addreleases", "--infile", batch}, genericAnswer},
		{"addartifact", append([]string{"addartifact"}, addArtifactArgs("--artifacts", jsonArg(t, []any{art(bom, "BOM", "b")}))...), genericAnswer},
		{"addartifact with an import artifact", append([]string{"addartifact"}, addArtifactArgs("--artifacts", jsonArg(t, []any{art(vex, "VEX", "v")}))...), importAnswer},
		{"addodeliverable", []string{"addodeliverable", "--releaseid", "r-1", "--odelid", "od-1", "--odelartsjson", jsonArg(t, []any{art(bom, "BOM", "x")})}, genericAnswer},
		{"getversion with an SCE artifact", []string{"getversion", "--branch", "main", "--component", "c", "--scearts", jsonArg(t, []any{art(bom, "BOM", "x")})}, genericAnswer},
		{"agent session add-artifact", []string{"agent", "session", "add-artifact", "s-1", "--file", bom, "--type", "AGENTIC_REPORT"}, genericAnswer},
	} {
		t.Run(c.name, func(t *testing.T) {
			auto := newCompressionServer(t, supportingSchema, c.answer)
			autoRes := runCompressionChild(t, auto.srv.URL, c.args)
			wantExit(t, autoRes, 0)
			off := newCompressionServer(t, supportingSchema, c.answer)
			offRes := runCompressionChild(t, off.srv.URL, append(append([]string{}, c.args...), "--upload-compression", "off"))
			wantExit(t, offRes, 0)
			autoUps, offUps := auto.uploads(), off.uploads()
			if len(autoUps) != 1 || len(offUps) != 1 {
				t.Fatalf("want one upload per run, got %d and %d", len(autoUps), len(offUps))
			}
			wantCompressed(t, "auto", autoUps[0], doc)
			wantRaw(t, "off", offUps[0], doc)
			wantSameRequestButCompression(t, c.name, autoUps[0], offUps[0])
			if off.reads() != 0 {
				t.Fatalf("off read the schema")
			}
			// the stand-in echoes the import check tag, whose value is new on every run
			nonce := regexp.MustCompile(`("key":"` + importCheckTagKey + `","value":")[0-9a-f]+"`)
			if nonce.ReplaceAllString(autoRes.stdout, "$1") != nonce.ReplaceAllString(offRes.stdout, "$1") || autoRes.stdout == "" {
				t.Fatalf("stdout differs or is empty:\n%s\n%s", autoRes, offRes)
			}
			if autoRes.stderr != offRes.stderr {
				t.Fatalf("stderr differs:\n%s\n%s", autoRes, offRes)
			}
		})
	}
}

// T-1482: the session report upload of agent session open/close goes compressed too.
func TestTheSessionReportUploadCompresses(t *testing.T) {
	withSessionGlobals(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("REARM_NO_TOKEN_CACHE", "true")
	savedClient, savedSetting := apiClient, uploadCompression
	t.Cleanup(func() {
		apiClient, uploadCompression = savedClient, savedSetting
		observeUpload(rearm.UploadReport{})
	})
	doc := textDoc(300 * 1024)
	var got []sentRequest
	for _, setting := range []uploadCompressionSetting{uploadCompressionAuto, uploadCompressionOff} {
		s := newCompressionServer(t, supportingSchema, genericAnswer)
		rearmUri, apiKeyId, apiKey = s.srv.URL, "FREEFORM__o__ord__1", "secret"
		apiClient, uploadCompression = nil, setting
		report := &sessionReport{body: doc, filename: "orientation.md", source: "orientation.md"}
		if err := uploadSessionReport("s-1", report, reportOrientation); err != nil {
			t.Fatalf("%s: %v", setting, err)
		}
		ups := s.uploads()
		if len(ups) != 1 {
			t.Fatalf("%s: want one upload, got %d", setting, len(ups))
		}
		got = append(got, ups[0])
	}
	wantCompressed(t, "auto", got[0], doc)
	wantRaw(t, "off", got[1], doc)
	wantSameRequestButCompression(t, "session report", got[0], got[1])
}

// The bodies of the server's refusals (design TPF-281 3.9) and PFA-3's 413.
const (
	unpackedLimitBody   = `{"message":"Request exceeds the upload limit after unpacking: the limit applies to the unpacked size of the files of one request","code":"UNPACKED_SIZE_LIMIT"}`
	invalidGzipBody     = `{"message":"A file sent with fileCompression GZIP is not one complete gzip stream","code":"INVALID_GZIP"}`
	misplacedMarkerBody = `{"message":"fileCompression must be set in the variables of the request, in the same object as the uploaded file it describes, and a compressed file belongs to one object only","code":"MISPLACED_MARKER"}`
	wireLimitBody       = `{"message":"Request exceeds the upload limit"}`
)

// T-1483: the words for each refusal, after a compressed and after a raw send.
func TestRefusedCompressedUploadMessages(t *testing.T) {
	dir := t.TempDir()
	doc := textDoc(3 * 1048576)
	bom := writeDoc(t, dir, "bom.json", doc)
	batch := filepath.Join(dir, "batch.json")
	b, _ := json.Marshal([]any{map[string]any{"component": "c", "branch": "main", "version": "1.0.0",
		"commits": []any{map[string]any{"commit": "abc", "commitMessage": "m", "artifacts": []any{art(bom, "BOM", "x")}}}}})
	if err := os.WriteFile(batch, b, 0o600); err != nil {
		t.Fatal(err)
	}
	commands := []struct {
		name  string
		args  []string
		batch bool
	}{
		{"addartifact", append([]string{"addartifact"}, addArtifactArgs("--artifacts", jsonArg(t, []any{art(bom, "BOM", "b")}))...), false},
		{"addreleases", []string{"addreleases", "--infile", batch}, true},
	}
	const unpacked = "3.0 MB"
	sizeOf := func(r sentRequest) string { return fmt.Sprintf("%.1f MB", float64(r.contentLength)/1048576) }
	for _, cmd := range commands {
		for _, c := range []struct {
			name       string
			status     int
			body       string
			off        bool
			compressed bool
			want       func(sent sentRequest) string
		}{
			{"413 UNPACKED_SIZE_LIMIT", 413, unpackedLimitBody, false, true, func(sentRequest) string {
				return "the files of this request are " + unpacked + " unpacked, which exceeds the upload limit of this server (HTTP 413). The CLI sent them compressed, but the limit applies to their unpacked size." + uploadLimitTail[len(" exceeds the upload limit of this server (HTTP 413)."):]
			}},
			{"PFA-3's 413 after a compressed send", 413, wireLimitBody, false, true, func(sent sentRequest) string {
				return "the request of " + sizeOf(sent) + uploadLimitTail + " The CLI sent the text files of this request compressed; unpacked, its files are " + unpacked + ", and the server applies its limit to that size too."
			}},
			{"PFA-3's 413 after a raw send", 413, wireLimitBody, true, false, func(sent sentRequest) string {
				return "the request of " + sizeOf(sent) + uploadLimitTail
			}},
			{"400 INVALID_GZIP", 400, invalidGzipBody, false, true, func(sentRequest) string {
				return "the server refused the compressed upload (HTTP 400, INVALID_GZIP): A file sent with fileCompression GZIP is not one complete gzip stream. Run the command again with --upload-compression off to send the files as they are."
			}},
			{"400 MISPLACED_MARKER", 400, misplacedMarkerBody, false, true, func(sentRequest) string {
				return "the server refused the compressed upload (HTTP 400, MISPLACED_MARKER): fileCompression must be set in the variables of the request, in the same object as the uploaded file it describes, and a compressed file belongs to one object only. Run the command again with --upload-compression off to send the files as they are."
			}},
		} {
			t.Run(cmd.name+" "+c.name, func(t *testing.T) {
				s := newCompressionServer(t, supportingSchema, func(sentRequest) (int, string) { return c.status, c.body })
				args := append([]string{}, cmd.args...)
				if c.off {
					args = append(args, "--upload-compression", "off")
				}
				res := runCompressionChild(t, s.srv.URL, args)
				wantExit(t, res, 1)
				ups := s.uploads()
				if len(ups) != 1 {
					t.Fatalf("want one upload, got %d: %s", len(ups), res)
				}
				if c.compressed {
					wantCompressed(t, c.name, ups[0], doc)
				} else {
					wantRaw(t, c.name, ups[0], doc)
				}
				want := c.want(ups[0])
				if cmd.batch && c.status == 413 {
					want += batchHint
				}
				if res.stdout != "Error: "+want+"\n" {
					t.Fatalf("stdout\ngot  %q\nwant %q", res.stdout, "Error: "+want+"\n")
				}
				if strings.Contains(res.stderr, "upload compression:") {
					t.Fatalf("no debug line without --debug: %s", res)
				}
			})
		}
	}
}

// A server's message is printed without control characters.
func TestCompressedUploadRefusalDropsControlCharacters(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", &rearm.StatusError{StatusCode: 400, Code: "INVALID_GZIP", Message: "not\x1b[2J gzip\r\n"})
	want := "the server refused the compressed upload (HTTP 400, INVALID_GZIP): not[2J gzip. Run the command again with --upload-compression off to send the files as they are."
	if got := describeError(err); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	// a 400 with another code, or none, keeps today's text
	for _, se := range []*rearm.StatusError{{StatusCode: 400, Code: "CALLER_NOT_VERIFIED"}, {StatusCode: 400}} {
		if got := describeError(se); got != "rearm: request failed with status 400" {
			t.Fatalf("got %q", got)
		}
	}
}

// T-1484: the --debug lines, one per file part, on stderr.
func TestUploadCompressionDebugLines(t *testing.T) {
	dir := t.TempDir()
	big, small, png := textDoc(300*1024), textDoc(20*1024), binaryDoc(300*1024)
	arts := []any{
		art(writeDoc(t, dir, "bom.json", big), "BOM", "b"),
		art(writeDoc(t, dir, "small.json", small), "BOM", "s"),
		art(writeDoc(t, dir, "image.png", png), "USER_DOCUMENT", "p"),
	}
	args := append([]string{"addartifact"}, addArtifactArgs("--artifacts", jsonArg(t, arts))...)

	s := newCompressionServer(t, supportingSchema, genericAnswer)
	res := runCompressionChild(t, s.srv.URL, append(append([]string{}, args...), "--debug", "true"))
	wantExit(t, res, 0)
	ups := s.uploads()
	if len(ups) != 1 || len(ups[0].parts) != 3 {
		t.Fatalf("want one upload of three parts: %s", res)
	}
	if !bytes.Equal(gunzipOne(t, ups[0].parts[0].body), big) || !bytes.Equal(ups[0].parts[1].body, small) || !bytes.Equal(ups[0].parts[2].body, png) {
		t.Fatalf("the parts are not what the lines say")
	}
	var lines []string
	for _, l := range res.stderrLines() {
		if strings.HasPrefix(l, "upload compression: ") {
			lines = append(lines, l)
		}
	}
	want := []string{
		fmt.Sprintf("upload compression: bom.json %d -> %d bytes (gzip)", len(big), len(ups[0].parts[0].body)),
		fmt.Sprintf("upload compression: small.json %d bytes sent as is (below 102400 bytes)", len(small)),
		fmt.Sprintf("upload compression: image.png %d bytes sent as is (format not compressed)", len(png)),
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("debug lines\ngot  %q\nwant %q\n%s", lines, want, res)
	}
	if strings.Contains(res.stdout, "upload compression:") {
		t.Fatalf("a debug line went to stdout: %s", res)
	}

	s = newCompressionServer(t, supportingSchema, genericAnswer)
	res = runCompressionChild(t, s.srv.URL, args)
	wantExit(t, res, 0)
	if strings.Contains(res.stderr, "upload compression:") || strings.Contains(res.stdout, "upload compression:") {
		t.Fatalf("without --debug no line is printed: %s", res)
	}
}

// T-1484: the reason of every raw outcome, including a server without the field and the switch.
func TestUploadCompressionDebugReasons(t *testing.T) {
	cases := map[rearm.UploadOutcome]string{
		rearm.UploadRawBelowThreshold:  "below 102400 bytes",
		rearm.UploadRawFormat:          "format not compressed",
		rearm.UploadRawNotSmaller:      "not smaller compressed",
		rearm.UploadRawServer:          "server does not support compressed uploads",
		rearm.UploadRawSwitchedOff:     "switched off",
		rearm.UploadRawNotArtifactFile: "not a file this CLI can compress",
		rearm.UploadRawNotSeekable:     "not a file this CLI can compress",
	}
	for o, reason := range cases {
		got := uploadDebugLine(rearm.UploadedFile{Filename: "f.json", OriginalBytes: 7, SentBytes: 7, Outcome: o})
		if want := "upload compression: f.json 7 bytes sent as is (" + reason + ")"; got != want {
			t.Errorf("%s: got %q, want %q", o, got, want)
		}
	}
	dir := t.TempDir()
	doc := textDoc(300 * 1024)
	args := append([]string{"addartifact"}, addArtifactArgs("--artifacts", jsonArg(t, []any{art(writeDoc(t, dir, "bom.json", doc), "BOM", "b")}))...)
	for _, c := range []struct {
		schema string
		more   []string
		reason string
	}{
		{olderSchema, nil, "server does not support compressed uploads"},
		{supportingSchema, []string{"--upload-compression", "off"}, "switched off"},
	} {
		s := newCompressionServer(t, c.schema, genericAnswer)
		res := runCompressionChild(t, s.srv.URL, append(append(append([]string{}, args...), c.more...), "--debug", "true"))
		wantExit(t, res, 0)
		want := fmt.Sprintf("upload compression: bom.json %d bytes sent as is (%s)", len(doc), c.reason)
		if !strings.Contains(res.stderr, want+"\n") {
			t.Fatalf("want %q: %s", want, res)
		}
		wantRaw(t, c.reason, s.uploads()[0], doc)
	}
}
