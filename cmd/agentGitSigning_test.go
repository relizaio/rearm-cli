package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rearm agent git commit's signing flags (task RD5-2): --signing-format is ssh, gpg or openpgp, anything else
// refused and nothing kept; gpg and openpgp mean the same, and git is given openpgp, the word it knows, also for
// an agent that has gpg kept (task TPF-436); a relative ssh --signing-key is kept as an absolute path, so a later
// commit from another directory still finds it, and a gpg key id is kept as given.

// Tester run 1, T-4; design row T-6945.
func TestGitCommitSigningFormatOtherThanSshGpgOrOpenpgpIsRefused(t *testing.T) {
	w := newGitWorld(t)
	gitCoAuthor, gitMessages = gCoAuthor, []string{"feat: x"}
	w.write("a.txt", "a\n")
	before := w.head()
	for _, f := range []string{"x509", "ssh2"} {
		gitSigningFormat, gitSigningKey = f, w.keyB
		code, _, errOut := w.commit("a.txt")
		if code != 1 || !strings.Contains(errOut, "--signing-format is ssh, gpg or openpgp, got: "+f) {
			t.Fatalf("%q: exit %d\n%s", f, code, errOut)
		}
		if w.head() != before || w.staged() != "" {
			t.Fatalf("%q: a refused commit wrote to the repository", f)
		}
		if id, err := readAgentIdentity(gAgent); err != nil || id.SigningFormat != "" || id.SigningKey != "" || id.CoAuthor != "" {
			t.Fatalf("%q: kept %+v %v", f, id, err)
		}
	}
	// The case is folded: SSH is ssh.
	gitSigningFormat = "SSH"
	if code, out, errOut := w.commit("a.txt"); code != 0 || !strings.Contains(out, "-c gpg.format=ssh ") {
		t.Fatalf("SSH: exit %d\n%s\n%s", code, out, errOut)
	}
}

// Tester run 1, T-6.
func TestGitCommitRelativeSshKeyIsKeptAbsolute(t *testing.T) {
	w := newGitWorld(t)
	rel, err := filepath.Rel(w.repo, w.keyB)
	if err != nil || filepath.IsAbs(rel) {
		t.Fatalf("rel %q %v", rel, err)
	}
	gitCoAuthor, gitMessages = gCoAuthor, []string{"feat: relative key"}
	gitSigningKey, gitSigningFormat = rel, "ssh"
	w.write("a.txt", "a\n")
	code, out, errOut := w.commit("a.txt")
	if code != 0 || !strings.Contains(out, "-c user.signingkey="+w.keyB+" ") {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	if id, err := readAgentIdentity(gAgent); err != nil || id.SigningKey != w.keyB {
		t.Fatalf("kept %+v %v, want the absolute %s", id, err, w.keyB)
	}
	// From a subdirectory, with no flags, the kept key still resolves and signs.
	w.write("sub/b.txt", "b\n")
	t.Chdir(filepath.Join(w.repo, "sub"))
	gitSigningKey, gitSigningFormat, gitCoAuthor, gitMessages = "", "", "", []string{"feat: from sub"}
	if code, out, errOut := w.commit("b.txt"); code != 0 {
		t.Fatalf("from sub: exit %d\n%s\n%s", code, out, errOut)
	}
	if state, fp := w.signer(); state != "G" || fp != gFingerprint(t, w.keyB) {
		t.Fatalf("signature %s %s, want G by key b", state, fp)
	}
}

const (
	gGpgKeyId  = "0123456789ABCDEF"
	gGpgKeyId2 = "FEDCBA9876543210"
)

// signWithGpgScript makes a small script the repository's gpg.program, so git signs in the openpgp format without
// a gpg or a key on the host; git itself still judges the word in gpg.format. The script answers as gpg does: the
// status line git looks for on stderr, a signature block on stdout. It returns the file of the script's calls.
func (w *gitWorld) signWithGpgScript() string {
	w.t.Helper()
	dir := w.t.TempDir()
	script, calls := filepath.Join(dir, "gpg-script"), filepath.Join(dir, "calls")
	body := `#!/bin/sh
printf '%s\n' "$*" >> '` + calls + `'
cat > /dev/null
printf '\n[GNUPG:] SIG_CREATED \n' >&2
printf '%s\n' '-----BEGIN PGP SIGNATURE-----' '' 'dGVzdA==' '-----END PGP SIGNATURE-----'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		w.t.Fatal(err)
	}
	gRun(w.t, w.repo, "", "config", "gpg.program", script)
	return calls
}

// wantOpenpgpCommit commits path and checks what git was given for the key id: the printed command, the call of
// the script and the signature in HEAD.
func (w *gitWorld) wantOpenpgpCommit(path, keyId, calls string) {
	w.t.Helper()
	before := w.head()
	code, out, errOut := w.commit(path)
	if code != 0 || !strings.Contains(out, "-c gpg.format=openpgp -c user.signingkey="+keyId+" ") {
		w.t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	if w.head() == before {
		w.t.Fatal("nothing was committed")
	}
	raw, err := os.ReadFile(calls)
	if err != nil {
		w.t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if last := lines[len(lines)-1]; !strings.HasSuffix(last, " -bsau "+keyId) {
		w.t.Fatalf("the signing program was called with %q, want -bsau %s", last, keyId)
	}
	if commit := gRun(w.t, w.repo, "", "cat-file", "commit", "HEAD"); !strings.Contains(commit, "\ngpgsig ") {
		w.t.Fatalf("no signature in the commit:\n%s", commit)
	}
}

func wantKeptOpenpgp(t *testing.T, keyId string) {
	t.Helper()
	if id, err := readAgentIdentity(gAgent); err != nil || id.SigningFormat != "openpgp" || id.SigningKey != keyId {
		t.Fatalf("kept %+v %v, want openpgp and %s", id, err, keyId)
	}
}

// Design row T-6946: both words, in any case, on the real git.
func TestGitCommitSigningFormatGpgAndOpenpgpGiveGitOpenpgp(t *testing.T) {
	for _, format := range []string{"gpg", "openpgp", "GPG"} {
		t.Run(format, func(t *testing.T) {
			w := newGitWorld(t)
			calls := w.signWithGpgScript()
			gitCoAuthor, gitMessages = gCoAuthor, []string{"feat: signed with a gpg key"}
			gitSigningFormat, gitSigningKey = format, gGpgKeyId
			w.write("a.txt", "a\n")
			w.wantOpenpgpCommit("a.txt", gGpgKeyId, calls)
			wantKeptOpenpgp(t, gGpgKeyId)
		})
	}
}

// Design row T-6947: an agent that has gpg kept, as older versions wrote it, commits without the flag, and a new
// key given alone is still an id and not a file.
func TestGitCommitKeptGpgGivesGitOpenpgp(t *testing.T) {
	w := newGitWorld(t)
	calls := w.signWithGpgScript()
	if err := writeAgentIdentity(&agentIdentityState{AgentUuid: gAgent, CoAuthor: gCoAuthor, SigningFormat: "gpg", SigningKey: gGpgKeyId}); err != nil {
		t.Fatal(err)
	}
	gitMessages = []string{"feat: the kept format"}
	w.write("a.txt", "a\n")
	w.wantOpenpgpCommit("a.txt", gGpgKeyId, calls)

	gitMessages, gitSigningKey = []string{"feat: another key"}, gGpgKeyId2
	w.write("b.txt", "b\n")
	w.wantOpenpgpCommit("b.txt", gGpgKeyId2, calls)
	wantKeptOpenpgp(t, gGpgKeyId2)
}
