package cmd

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"reflect"
	"strconv"
	"strings"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
)

// devops delsecrets and the registry host (task TPF-370, design section 4, rows T-4063, T-4064 and
// T-4084 to T-4088): the command asks for registryHost and prints it beside login, password and
// type; against a server that does not know the field it asks once more without it, prints the
// three keys as before and writes a note on stderr; it prints a host only when it is of the form.
// Every child run here is also held to the marker rule of T-4088 (delSecretsRun).

const (
	delSecretsLogin    = "LOGIN-MARKER-370"
	delSecretsPassword = "PASSWORD-MARKER-370"
	delSecretsInstance = "00000000-0000-0000-0000-000000000001"

	// E-FIELD: a server without the field, in the current message layout.
	delSecretsEField = `{"message":"Validation error (FieldUndefined@[deliverableDownloadSecrets/registryHost]) : Field 'registryHost' in type 'ComponentAuthentication' is undefined","extensions":{"classification":"ValidationError"}}`
	// E-OLD: the same in the earlier message layout, without extensions.
	delSecretsEOldMessage = "Validation error of type FieldUndefined: Field 'registryHost' in type 'ComponentAuthentication' is undefined @ 'deliverableDownloadSecrets/registryHost'"
	// E-LOGIN: E-FIELD naming login instead of registryHost.
	delSecretsELoginMessage = "Validation error (FieldUndefined@[deliverableDownloadSecrets/login]) : Field 'login' in type 'ComponentAuthentication' is undefined"
	// E-SUB: another validation error that names the field.
	delSecretsESubMessage   = "Validation error (SubselectionRequired@[deliverableDownloadSecrets/registryHost]) : Subselection required for type 'Host' of field 'registryHost'"
	delSecretsEFieldMessage = "Validation error (FieldUndefined@[deliverableDownloadSecrets/registryHost]) : Field 'registryHost' in type 'ComponentAuthentication' is undefined"

	// A-HOST and A-THREE.
	delSecretsAHost  = `{"data":{"deliverableDownloadSecrets":{"login":"LOGIN-MARKER-370","password":"PASSWORD-MARKER-370","type":"CREDS","registryHost":"registry.example.com:8443"}}}`
	delSecretsAThree = `{"data":{"deliverableDownloadSecrets":{"login":"LOGIN-MARKER-370","password":"PASSWORD-MARKER-370","type":"CREDS"}}}`

	delSecretsStdoutHost  = `{"deliverableDownloadSecrets":{"login":"LOGIN-MARKER-370","password":"PASSWORD-MARKER-370","type":"CREDS","registryHost":"registry.example.com:8443"}}`
	delSecretsStdoutThree = `{"deliverableDownloadSecrets":{"login":"LOGIN-MARKER-370","password":"PASSWORD-MARKER-370","type":"CREDS"}}`

	delSecretsNoteLine     = "Note: this ReARM server does not know the field registryHost; the download secrets are printed without a registry host.\n"
	delSecretsBadHostLine  = "Error: the server answered a registryHost that is not a lower-case host name with an optional port; the download secrets are not printed.\n"
	delSecretsWithoutField = "DeliverableDownloadSecretsWithoutHost"
)

var delSecretsDigest = "sha256:" + strings.Repeat("a", 64)

func delSecretsArgs() []string {
	return []string{"--instance", delSecretsInstance, "--deldigest", delSecretsDigest}
}

// delSecretsAnswer is one fake answer: an HTTP status and a body.
type delSecretsAnswer struct {
	status int
	body   string
}

func delSecretsOK(body string) delSecretsAnswer { return delSecretsAnswer{status: 200, body: body} }

// delSecretsRun runs devops delsecrets in a child process against a server that gives the answers
// in order, and holds the run to the marker rule (T-4088): neither marker is ever on stderr; on
// stdout each marker stands exactly once in a run that ends 0 (when the server answered it) and
// never in a run that ends otherwise; no argument given to the child holds a marker.
func delSecretsRun(t *testing.T, answers ...delSecretsAnswer) (childResult, []recordedRequest) {
	t.Helper()
	f := newFakeServer(t, func(n int, r recordedRequest) (int, string) {
		if n >= len(answers) {
			return 200, `{"errors":[{"message":"unexpected request"}]}`
		}
		return answers[n].status, answers[n].body
	})
	args := delSecretsArgs()
	res := runImportChild(t, f.srv.URL, "delsecrets", args, childOpts{})
	reqs, _ := f.recorded()

	for _, marker := range []string{delSecretsLogin, delSecretsPassword} {
		for _, a := range args {
			if strings.Contains(a, marker) {
				t.Fatalf("an argument holds %s: %q", marker, a)
			}
		}
		if strings.Contains(res.stderr, marker) {
			t.Fatalf("stderr holds %s:\n%s", marker, res)
		}
		answered := 0
		for _, a := range answers {
			if strings.Contains(a.body, marker) {
				answered = 1
			}
		}
		count := strings.Count(res.stdout, marker)
		if res.exit == 0 && count != answered {
			t.Fatalf("stdout holds %s %d times, want %d:\n%s", marker, count, answered, res)
		}
		if res.exit != 0 && count != 0 {
			t.Fatalf("a failed run printed %s:\n%s", marker, res)
		}
	}
	return res, reqs
}

func delSecretsWant(t *testing.T, res childResult, reqs []recordedRequest, nReqs int, stdout, stderr string, exit int) {
	t.Helper()
	if res.exit != exit || res.stdout != stdout || res.stderr != stderr {
		t.Fatalf("want exit %d, stdout %q, stderr %q; got\n%s", exit, stdout, stderr, res)
	}
	if len(reqs) != nReqs {
		t.Fatalf("want %d requests, got %d", nReqs, len(reqs))
	}
}

func delSecretsVariables(t *testing.T, r recordedRequest) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(r.Variables, &v); err != nil {
		t.Fatalf("variables %s: %v", r.Variables, err)
	}
	return v
}

func delSecretsWithHostValue(value string) string {
	return `{"data":{"deliverableDownloadSecrets":{"login":"LOGIN-MARKER-370","password":"PASSWORD-MARKER-370","type":"CREDS","registryHost":` + value + `}}}`
}

// T-4063: a server with the field; one request, the pinned operation, the four keys; an agent that
// reads three keys still reads them.
func TestDelSecretsPrintsTheRegistryHost(t *testing.T) {
	res, reqs := delSecretsRun(t, delSecretsOK(delSecretsAHost))
	delSecretsWant(t, res, reqs, 1, delSecretsStdoutHost, "", 0)

	r := reqs[0]
	if r.OperationName != "DeliverableDownloadSecrets" {
		t.Fatalf("operation name %q", r.OperationName)
	}
	if r.Query != rearm.DeliverableDownloadSecrets_Operation || !strings.Contains(r.Query, "registryHost") {
		t.Fatalf("the query is not the pinned operation with registryHost: %q", r.Query)
	}
	want := map[string]any{"deliverableDigest": delSecretsDigest, "instanceUuid": delSecretsInstance, "instanceUri": "", "namespace": "default"}
	if got := delSecretsVariables(t, r); !reflect.DeepEqual(got, want) {
		t.Fatalf("variables %v, want %v", got, want)
	}

	var older struct {
		Wrapper struct {
			Login    string `json:"login"`
			Password string `json:"password"`
			Type     string `json:"type"`
		} `json:"deliverableDownloadSecrets"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &older); err != nil {
		t.Fatal(err)
	}
	if older.Wrapper.Login != delSecretsLogin || older.Wrapper.Password != delSecretsPassword || older.Wrapper.Type != "CREDS" {
		t.Fatalf("a three-key reader got %+v", older.Wrapper)
	}
}

// T-4064: a server without the field; one repeat without it, the three keys as before, the note.
func TestDelSecretsAsksAgainWithoutTheHost(t *testing.T) {
	res, reqs := delSecretsRun(t, delSecretsOK(`{"errors":[`+delSecretsEField+`]}`), delSecretsOK(delSecretsAThree))
	delSecretsWant(t, res, reqs, 2, delSecretsStdoutThree, delSecretsNoteLine, 0)

	second := reqs[1]
	if second.OperationName != delSecretsWithoutField {
		t.Fatalf("second operation name %q", second.OperationName)
	}
	if strings.Contains(second.Query, "registryHost") {
		t.Fatalf("the second query asks for registryHost: %q", second.Query)
	}
	if first, again := delSecretsVariables(t, reqs[0]), delSecretsVariables(t, second); !reflect.DeepEqual(first, again) {
		t.Fatalf("the second request's variables %v differ from the first's %v", again, first)
	}
}

// T-4084: a null host is printed as null, the key present.
func TestDelSecretsPrintsANullHost(t *testing.T) {
	cases := []struct{ answer, stdout string }{
		{delSecretsWithHostValue("null"),
			`{"deliverableDownloadSecrets":{"login":"LOGIN-MARKER-370","password":"PASSWORD-MARKER-370","type":"CREDS","registryHost":null}}`},
		{`{"data":{"deliverableDownloadSecrets":{"login":"","password":"","type":"NOCREDS","registryHost":null}}}`,
			`{"deliverableDownloadSecrets":{"login":"","password":"","type":"NOCREDS","registryHost":null}}`},
		{`{"data":{"deliverableDownloadSecrets":null}}`,
			`{"deliverableDownloadSecrets":{"login":"","password":"","type":"","registryHost":null}}`},
	}
	for i, c := range cases {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			res, reqs := delSecretsRun(t, delSecretsOK(c.answer))
			delSecretsWant(t, res, reqs, 1, c.stdout, "", 0)
		})
	}
}

// T-4085: only the server's own statement that it lacks registryHost, in every entry, asks again.
func TestDelSecretsAsksAgainOnlyForTheMissingField(t *testing.T) {
	errs := func(entries ...string) delSecretsAnswer {
		return delSecretsOK(`{"errors":[` + strings.Join(entries, ",") + `]}`)
	}
	msg := func(m string) string { return `{"message":` + strconv.Quote(m) + `}` }
	eOld := msg(delSecretsEOldMessage)
	eLogin := `{"message":` + strconv.Quote(delSecretsELoginMessage) + `,"extensions":{"classification":"ValidationError"}}`
	eSub := msg(delSecretsESubMessage)
	eAuth := msg("Not authorized")

	type row struct {
		name    string
		answers []delSecretsAnswer
		nReqs   int
		stdout  string // exact, unless prefix is set
		prefix  bool
		stderr  string
		exit    int
	}
	rows := []row{
		{"field undefined with null data", []delSecretsAnswer{delSecretsOK(`{"data":null,"errors":[` + delSecretsEField + `]}`), delSecretsOK(delSecretsAThree)},
			2, delSecretsStdoutThree, false, delSecretsNoteLine, 0},
		{"field undefined in the earlier layout", []delSecretsAnswer{errs(eOld), delSecretsOK(delSecretsAThree)},
			2, delSecretsStdoutThree, false, delSecretsNoteLine, 0},
		{"not authorized", []delSecretsAnswer{errs(eAuth)},
			1, "Error: Not authorized\n", false, "", 1},
		{"another field undefined", []delSecretsAnswer{errs(eLogin)},
			1, "Error: " + delSecretsELoginMessage + "\n", false, "", 1},
		{"another validation error naming the field", []delSecretsAnswer{errs(eSub)},
			1, "Error: " + delSecretsESubMessage + "\n", false, "", 1},
		{"field undefined beside another error", []delSecretsAnswer{errs(delSecretsEField, eAuth)},
			1, "Error: " + delSecretsEFieldMessage + "; Not authorized\n", false, "", 1},
		{"the repeat fails", []delSecretsAnswer{errs(delSecretsEField), errs(msg("Wrong deliverable"))},
			2, "Error: Wrong deliverable\n", false, "", 1},
		// The client tries the query once more after a 5xx; a 5xx never asks again without registryHost.
		{"HTTP 500", []delSecretsAnswer{{status: 500, body: "gateway"}, {status: 500, body: "gateway"}},
			2, "Error: rearm: request failed with status 500 (tried twice)", true, "", 1},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			res, reqs := delSecretsRun(t, r.answers...)
			if r.prefix {
				if res.exit != r.exit || !strings.HasPrefix(res.stdout, r.stdout) || res.stderr != r.stderr || len(reqs) != r.nReqs {
					t.Fatalf("want exit %d, stdout starting %q, stderr %q, %d requests; got %d requests\n%s", r.exit, r.stdout, r.stderr, r.nReqs, len(reqs), res)
				}
				return
			}
			delSecretsWant(t, res, reqs, r.nReqs, r.stdout, r.stderr, r.exit)
		})
	}
}

// A brief server fault on the secrets query (CPROP-57 T-5705): the client sends the same query once
// more; a lasting fault prints the error once and no secrets, a recovered one prints the secrets once;
// neither asks again without registryHost nor writes a note.
func TestDelSecretsBriefServerFault(t *testing.T) {
	cases := []struct {
		name    string
		answers []delSecretsAnswer
		stdout  string
		exit    int
	}{
		{"lasting", []delSecretsAnswer{{status: 500, body: "gateway"}, {status: 500, body: "gateway"}},
			"Error: rearm: request failed with status 500 (tried twice): gateway\n", 1},
		{"recovered", []delSecretsAnswer{{status: 503, body: "busy"}, delSecretsOK(delSecretsAHost)},
			delSecretsStdoutHost, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, reqs := delSecretsRun(t, c.answers...)
			delSecretsWant(t, res, reqs, 2, c.stdout, "", c.exit)
			for _, r := range reqs {
				if r.OperationName != "DeliverableDownloadSecrets" {
					t.Fatalf("want only DeliverableDownloadSecrets, got %s", r.OperationName)
				}
			}
			if a, b := delSecretsVariables(t, reqs[0]), delSecretsVariables(t, reqs[1]); !reflect.DeepEqual(a, b) {
				t.Fatalf("the second try must send the same variables: %v, %v", a, b)
			}
		})
	}
}

// T-4086: the form of a registryHost, as a whole text of at most 259 bytes.
func TestDelSecretsRegistryHostForm(t *testing.T) {
	n253 := strings.Repeat("a.", 126) + "a"
	n255 := strings.Repeat("a.", 127) + "a"
	if len(n253) != 253 || len(n255) != 255 {
		t.Fatalf("fixture lengths %d %d", len(n253), len(n255))
	}
	accepted := []string{"registry.example.com", "registry.example.com:8443", "localhost:5000", "10.0.0.5:5000", "a",
		"123456789012.dkr.ecr.eu-west-1.amazonaws.com", "registry.example.com:99999", n253 + ":12345"}
	refused := []string{"", "Registry.example.com", "oci://registry.example.com", "https://registry.example.com",
		"registry.example.com/charts", "registry.example.com:", "registry.example.com:123456", "registry.example.com:80a",
		" registry.example.com", "registry.example.com ", "registry.example.com\n", "registry.exa\tmple.com",
		"registry.exa\x00mple.com", "registry.ex\xc3\xa4mple.com",
		"-registry.example.com", "registry-.example.com", "registry..example.com", ".registry.example.com",
		"registry.example.com.", "registry_1.example.com", "user@registry.example.com", "user:pw@registry.example.com",
		"[::1]:5000", n255 + ":1234"}
	if len(n253+":12345") != 259 || len(n255+":1234") != 260 {
		t.Fatal("fixture lengths at the bound")
	}
	for _, h := range accepted {
		if !isRegistryHostForm(h) {
			t.Errorf("refused %q", h)
		}
	}
	for _, h := range refused {
		if isRegistryHostForm(h) {
			t.Errorf("accepted %q", h)
		}
	}
}

// T-4087: a host not of the form ends the command with exit 1 and nothing on stdout.
func TestDelSecretsRefusesAHostNotOfTheForm(t *testing.T) {
	values := []string{`"Registry.Example.com"`, `"registry.example.com/charts"`, `"oci://registry.example.com"`, `""`,
		`"registry.example.com "`, `5000`}
	for _, v := range values {
		t.Run(v, func(t *testing.T) {
			res, reqs := delSecretsRun(t, delSecretsOK(delSecretsWithHostValue(v)))
			delSecretsWant(t, res, reqs, 1, "", delSecretsBadHostLine, 1)
		})
	}
}

// T-4088, the source part: the command starts no program and writes no log line.
func TestDelSecretsSourceStartsNoProgramAndLogsNothing(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "delSecrets.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if path == "os/exec" || path == "log" {
			t.Fatalf("cmd/delSecrets.go imports %s", path)
		}
	}
}
