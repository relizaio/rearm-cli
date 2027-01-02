package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
)

// enrollkey looks at its options and at the key file before it sends anything.

const (
	keyFiller = "bm90LWEta2V5LWp1c3QtYS1maWxsZXI="

	publicSSHKey         = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIArTPLanVIJBOxjHZ9dX0vMIWw7d67GSSfUDQY3tfsdt agent@example.invalid"
	publicSSHFingerprint = "SHA256:4sEp7T6fwavVpZS6mMeJXi8/gQAKT5+TV54endeU0HI"
	publicGPGFingerprint = "949DCAB45D48994685C5F751AB6DFB93902AB610"
	publicGPGKey         = `-----BEGIN PGP PUBLIC KEY BLOCK-----

mDMEazku9BYJKwYBBAHaRw8BAQdAELbBm6JTPT5D/x39OlJL1QS2pCtMQ5xxTIe6
T/2wEPq0HUFnZW50IDxhZ2VudEBleGFtcGxlLmludmFsaWQ+iJAEExYKADgWIQSU
ncq0XUiZRoXF91GrbfuTkCq2EAUCazku9AIbAwULCQgHAgYVCgkICwIEFgIDAQIe
AQIXgAAKCRCrbfuTkCq2EDQeAP91y/0Ok6yBb0D0P/h90ZCykXFSs0MTYxitCOCt
X1a3PAD8DlB5Zp0itrR3r+tJSf9Y6d6QesRuE0zM6qQd7buhvwQ=
=7noi
-----END PGP PUBLIC KEY BLOCK-----
`

	howToGetThePublicKey = "Give --pubkey-file the path of the public key: for SSH the file that ends with .pub " +
		"(ssh-keygen -y -f <key file> prints it), for GPG a file made with gpg --armor --output <file> --export <key id>. " +
		"Agents: see rearm agent orientation --section signing-key.\n"
)

func privateKeyText(option string) string {
	return "Error: " + option + " holds a private key. Nothing was sent. You can keep the key pair if the private key was " +
		"never sent or printed before. " + howToGetThePublicKey
}

func notPlainText() string {
	return "Error: --pubkey-file is not plain text. Nothing was sent. " + howToGetThePublicKey
}

// privateKeys are no keys: the lines of each format, put together from parts, around a filler.
func privateKeys() map[string]string {
	private := "PRIVATE" + " KEY"
	block := func(dashes, name string) string {
		return dashes + "BEGIN " + name + dashes + "\n" + keyFiller + "\n" + dashes + "END " + name + dashes + "\n"
	}
	return map[string]string{
		"OpenSSH": block("-----", "OPENSSH "+private),
		"PEM":     block("-----", "RSA "+private),
		"PKCS8":   block("-----", private),
		"PGP":     block("-----", "PGP "+private+" BLOCK"),
		"SSH2":    strings.ReplaceAll(block("---- ", "SSH2 ENCRYPTED "+private), private+"---- ", private+" ----"),
		"PuTTY":   "PuTTY-User-" + "Key-File-3: ssh-ed25519\nPrivate-Lines: 1\n" + keyFiller + "\n",
	}
}

type enrollkeyOptions struct {
	Format, PubkeyFile, Fingerprint, Identity string
}

type enrollkeyRun struct {
	exit           int
	stdout, stderr string
	requests       int32
	variables      map[string]any
}

// enrollkeyChild runs the command in a process of its own against a server that counts.
func enrollkeyChild(t *testing.T, options enrollkeyOptions, env ...string) enrollkeyRun {
	t.Helper()
	var run enrollkeyRun
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&run.requests, 1)
		var req struct {
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		run.variables = req.Variables
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"enrollSigningKeyProgrammatic": map[string]any{"uuid": "k-1"}}})
	}))
	defer srv.Close()
	given, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestEnrollkeyChild$")
	child.Env = append(append(os.Environ(), "REARM_TEST_ENROLLKEY_CHILD="+srv.URL,
		"REARM_TEST_ENROLLKEY_OPTIONS="+string(given), "GNUPGHOME="+t.TempDir()), env...)
	var stdout, stderr strings.Builder
	child.Stdout, child.Stderr = &stdout, &stderr
	if err := child.Run(); err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		run.exit = exit.ExitCode()
	}
	run.stdout, run.stderr = stdout.String(), stderr.String()
	return run
}

// TestEnrollkeyChild is the process that enrollkeyChild starts; on its own it does nothing.
func TestEnrollkeyChild(t *testing.T) {
	url := os.Getenv("REARM_TEST_ENROLLKEY_CHILD")
	if url == "" {
		t.Skip("runs as a child process only")
	}
	c, err := rearm.New(url, "id", "secret", rearm.WithoutTokenExchange())
	if err != nil {
		os.Exit(3)
	}
	apiClient = c
	var options enrollkeyOptions
	if err := json.Unmarshal([]byte(os.Getenv("REARM_TEST_ENROLLKEY_OPTIONS")), &options); err != nil {
		os.Exit(3)
	}
	enrollAgentUuid, enrollKeyFormat = "a-1", options.Format
	enrollPubkeyFile, enrollFingerprint, enrollKeyIdentity = options.PubkeyFile, options.Fingerprint, options.Identity
	agentEnrollkeyCmd.Run(agentEnrollkeyCmd, nil)
	os.Exit(0)
}

func keyFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// assertRefused: exit 1, the text alone on stderr, nothing on stdout, no request, nothing of the key.
func assertRefused(t *testing.T, run enrollkeyRun, text string) {
	t.Helper()
	if run.exit != 1 || run.requests != 0 || run.stdout != "" {
		t.Errorf("exit %d, %d requests, stdout %q", run.exit, run.requests, run.stdout)
	}
	if run.stderr != text {
		t.Errorf("stderr:\n%q\nwant:\n%q", run.stderr, text)
	}
	if strings.Contains(run.stdout+run.stderr, keyFiller) {
		t.Error("the output holds a part of the key")
	}
}

func TestEnrollkeyRefusesAFileWithAPrivateKey(t *testing.T) {
	for name, key := range privateKeys() {
		for place, text := range map[string]string{
			"alone":                   key,
			"behind a public SSH key": publicSSHKey + "\n" + key,
			"behind a public GPG key": publicGPGKey + key,
			"with a NUL byte":         key + "\x00",
		} {
			for _, format := range []string{"SSH", "GPG"} {
				for _, fingerprint := range []string{"", publicSSHFingerprint} {
					t.Run(strings.Join([]string{name, place, format, fingerprint}, "/"), func(t *testing.T) {
						t.Parallel()
						assertRefused(t, enrollkeyChild(t, enrollkeyOptions{format, keyFile(t, text), fingerprint, "agent"}),
							privateKeyText("--pubkey-file"))
					})
				}
			}
		}
	}
}

func TestEnrollkeyRefusesAFileThatIsNotPlainText(t *testing.T) {
	utf16 := strings.Join(strings.Split(publicSSHKey, ""), "\x00") + "\x00"
	for name, text := range map[string]string{"binary": "\x99\x01\x00\x01", "UTF-16": utf16, "at the end": publicSSHKey + "\x00"} {
		for _, fingerprint := range []string{"", publicSSHFingerprint} {
			t.Run(name+"/"+fingerprint, func(t *testing.T) {
				assertRefused(t, enrollkeyChild(t, enrollkeyOptions{"SSH", keyFile(t, text), fingerprint, "agent"}), notPlainText())
			})
		}
	}
}

func TestEnrollkeyRefusesAPrivateKeyAsAnOption(t *testing.T) {
	for name, key := range privateKeys() {
		public := keyFile(t, publicSSHKey)
		for option, options := range map[string]enrollkeyOptions{
			"--pubkey-file": {"SSH", key, "", "agent"},
			"--fingerprint": {"SSH", public, key, "agent"},
			"--identity":    {"SSH", public, publicSSHFingerprint, key},
		} {
			t.Run(name+"/"+option, func(t *testing.T) {
				assertRefused(t, enrollkeyChild(t, options), privateKeyText(option))
			})
		}
	}
}

func TestEnrollkeySendsAPublicKey(t *testing.T) {
	for _, key := range []struct{ format, tool, text, fingerprint string }{
		{"SSH", "ssh-keygen", publicSSHKey, publicSSHFingerprint},
		{"GPG", "gpg", publicGPGKey, publicGPGFingerprint},
	} {
		for _, given := range []string{"", "given"} {
			t.Run(key.format+"/"+given, func(t *testing.T) {
				want := given
				if given == "" {
					if _, err := exec.LookPath(key.tool); err != nil {
						t.Skip(key.tool + " is not installed")
					}
					want = key.fingerprint
				}
				run := enrollkeyChild(t, enrollkeyOptions{key.format, keyFile(t, key.text+"\n"), given, "agent"})
				if run.exit != 0 || run.requests != 1 || run.stderr != "" || !strings.Contains(run.stdout, "k-1") {
					t.Fatalf("exit %d, %d requests, stdout %q, stderr %q", run.exit, run.requests, run.stdout, run.stderr)
				}
				wantVariables := map[string]any{"signingKey": map[string]any{"format": key.format, "ownerType": "AGENT",
					"ownerUuid": "a-1", "fingerprint": want, "pubKey": strings.TrimSpace(key.text), "identity": "agent"}}
				if !reflect.DeepEqual(run.variables, wantVariables) {
					t.Errorf("sent %v\nwant %v", run.variables, wantVariables)
				}
			})
		}
	}
}

func TestEnrollkeyWithoutTheLocalTools(t *testing.T) {
	for _, format := range []string{"SSH", "GPG"} {
		t.Run(format, func(t *testing.T) {
			private := keyFile(t, privateKeys()["OpenSSH"])
			assertRefused(t, enrollkeyChild(t, enrollkeyOptions{format, private, "", "agent"}, "PATH="),
				privateKeyText("--pubkey-file"))

			run := enrollkeyChild(t, enrollkeyOptions{format, keyFile(t, publicSSHKey), "", "agent"}, "PATH=")
			if run.exit != 1 || run.requests != 0 || !strings.HasPrefix(run.stderr, "Could not derive fingerprint locally: ") ||
				!strings.HasSuffix(run.stderr, "Pass --fingerprint explicitly or install ssh-keygen / gpg.\n") {
				t.Errorf("exit %d, %d requests, stderr %q", run.exit, run.requests, run.stderr)
			}
		})
	}
}
