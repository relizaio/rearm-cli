package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
)

// devops setsecretcert ends with an error when the certificate was not stored (task TPF-355; design
// TPF-350 3.6 D5, tests T-4430 to T-4433). Only the boolean true is success; false, null, a missing member
// or a GraphQL error end with status 1, and the reason goes to standard error. Each command case runs the
// real Execute in a child of the test binary against a stand-in server that answers one fixed body.

const setSecretCertChildEnv = "SETSECRETCERT_TEST_CHILD"

// The sentence of design 3.6, written out here, never computed by the code under test.
const wantNotStoredLine = "Error: ReARM did not store the certificate (its answer was false). A different certificate" +
	" may be stored for this instance. A user who may change the instance replaces or removes the property" +
	" SEALED_SECRETS_CERT on the page of the instance."

// The refusal sentence of a newer ReARM (DIFFERENT_CERTIFICATE_STORED of design 3.3), as its server answers it.
const hubRefusalSentence = "A different sealed-secrets certificate is stored for this instance, and the key of the" +
	" instance cannot replace it. A user who may change the instance replaces or removes the property" +
	" SEALED_SECRETS_CERT on the page of the instance."

// TestSetSecretCertChild is the child process of the command cases below; it does nothing otherwise.
func TestSetSecretCertChild(t *testing.T) {
	url := os.Getenv(setSecretCertChildEnv)
	if url == "" {
		t.Skip("runs only as the child of a devops setsecretcert test")
	}
	c, err := rearm.New(url, "id", "secret", rearm.WithoutTokenExchange())
	if err != nil {
		os.Exit(90)
	}
	apiClient = c
	rootCmd.SetArgs([]string{"devops", "setsecretcert", "--cert", "x"})
	Execute()
	os.Exit(0)
}

// setSecretCertServer answers every GraphQL request with body and keeps the variables of each request.
type setSecretCertServer struct {
	mu        sync.Mutex
	variables []map[string]any
}

func newSetSecretCertServer(t *testing.T, body string) (*setSecretCertServer, string) {
	t.Helper()
	s := &setSecretCertServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Variables map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(raw, &req)
		s.mu.Lock()
		s.variables = append(s.variables, req.Variables)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return s, srv.URL
}

// runSetSecretCert runs devops setsecretcert --cert x in a child against url, with a fresh HOME and no
// REARM_ variable, and returns its status, standard output and standard error.
func runSetSecretCert(t *testing.T, url string) (int, string, string) {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^TestSetSecretCertChild$")
	env := []string{setSecretCertChildEnv + "=" + url, "HOME=" + t.TempDir()}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "REARM_") || strings.HasPrefix(kv, "HOME=") || strings.HasPrefix(kv, setSecretCertChildEnv+"=") {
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

// T-4430, the task's first test: an answer of false ends with status 1, false on standard output and the
// sentence on standard error.
func TestSetSecretCertAnsweredFalseEndsWithStatusOne(t *testing.T) {
	_, url := newSetSecretCertServer(t, `{"data":{"setInstanceSealedSecretCert":false}}`)
	status, stdout, stderr := runSetSecretCert(t, url)
	if status != 1 {
		t.Errorf("status = %d, want 1\nstdout: %q\nstderr: %q", status, stdout, stderr)
	}
	if stdout != "false\n" {
		t.Errorf("stdout = %q, want %q", stdout, "false\n")
	}
	if stderr != wantNotStoredLine+"\n" {
		t.Errorf("stderr = %q, want %q", stderr, wantNotStoredLine+"\n")
	}
}

// T-4431: an answer of true ends with status 0 and true on standard output; the request carries the
// certificate as given.
func TestSetSecretCertAnsweredTrueEndsWithStatusZero(t *testing.T) {
	srv, url := newSetSecretCertServer(t, `{"data":{"setInstanceSealedSecretCert":true}}`)
	status, stdout, stderr := runSetSecretCert(t, url)
	if status != 0 {
		t.Errorf("status = %d, want 0\nstdout: %q\nstderr: %q", status, stdout, stderr)
	}
	if stdout != "true\n" {
		t.Errorf("stdout = %q, want %q", stdout, "true\n")
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.variables) != 1 {
		t.Fatalf("the server saw %d requests, want 1", len(srv.variables))
	}
	if got := srv.variables[0]["sealedCert"]; got != "x" {
		t.Errorf("the variable sealedCert = %#v, want %q", got, "x")
	}
}

// T-4432: the refusal of a newer ReARM, an error with a null value, ends with status 1, Error: and the
// server's sentence on standard error, and nothing on standard output.
func TestSetSecretCertRefusedByTheServerEndsWithStatusOne(t *testing.T) {
	body := `{"errors":[{"message":"` + hubRefusalSentence + `","locations":[{"line":2,"column":3}],` +
		`"path":["setInstanceSealedSecretCert"],"extensions":{"code":"SEALED_CERT_REFUSED",` +
		`"reason":"DIFFERENT_CERTIFICATE_STORED","classification":"BAD_REQUEST"}}],` +
		`"data":{"setInstanceSealedSecretCert":null}}`
	_, url := newSetSecretCertServer(t, body)
	status, stdout, stderr := runSetSecretCert(t, url)
	if status != 1 {
		t.Errorf("status = %d, want 1\nstdout: %q\nstderr: %q", status, stdout, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	if want := "Error: " + hubRefusalSentence + "\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

// T-4433: only the boolean true is success; null, a missing member and the text true are not.
func TestSetSecretCertOutcomeOnlyTheBooleanTrueIsSuccess(t *testing.T) {
	cases := []struct {
		name string
		data map[string]interface{}
	}{
		{"null", map[string]interface{}{"setInstanceSealedSecretCert": nil}},
		{"no member", map[string]interface{}{}},
		{"the text true", map[string]interface{}{"setInstanceSealedSecretCert": "true"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, status := setSecretCertOutcome(c.data, nil)
			if stdout != "false" || stderr != wantNotStoredLine || status != 1 {
				t.Errorf("setSecretCertOutcome = (%q, %q, %d), want (%q, %q, 1)", stdout, stderr, status, "false", wantNotStoredLine)
			}
		})
	}
}
