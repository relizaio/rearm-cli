/*
Copyright Reliza Incorporated. 2019 - 2026. Licensed under the terms of Apache-2.0.
*/

package cmd

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

// Enrols a public key against an existing Agent so the verifier can
// match commit signatures back to that agent. The keys of a
// committer are enrolled on the page of the committer.
//
// Fingerprint is derived from the local --pubkey-file:
//
//   SSH — `ssh-keygen -lf <pubkey>` → `SHA256:<base64>`
//   GPG — `gpg --with-colons --show-keys` → `fpr:::...:<hex>:`
//
// The user can override with --fingerprint when the local tool is
// not available (e.g. CI shipping a pre-computed value).

// The words that tools write around a private key, and never around a
// public one.
var privateKeyMarks = []string{
	"PRIVATE KEY-----",      // OpenSSH, PEM and PKCS#8
	"PGP PRIVATE KEY BLOCK", // gpg --armor --export-secret-keys
	"PRIVATE KEY ----",      // SSH2
	"PuTTY-User-Key-File-",  // PuTTY
}

const (
	privateKeyRefusal = "holds a private key. Nothing was sent. You can keep the key pair if the private key" +
		" was never sent or printed before."
	notPlainTextRefusal = "is not plain text. Nothing was sent."
	publicKeyAdvice     = "Give --pubkey-file the path of the public key: for SSH the file that ends with .pub" +
		" (ssh-keygen -y -f <key file> prints it), for GPG a file made with gpg --armor --output <file>" +
		" --export <key id>. Agents: see rearm agent orientation --section signing-key."
)

var (
	enrollAgentUuid   string
	enrollKeyFormat   string
	enrollPubkeyFile  string
	enrollFingerprint string
	enrollKeyIdentity string
)

var agentEnrollkeyCmd = &cobra.Command{
	Use:   "enrollkey",
	Short: "Enrol a public key for an Agent so the verifier can match its commits",
	Long: `Binds a public key to an existing agent row. Subsequent signed commits
attributed to this agent (via the ReARM-Agent: trailer) verify only
when the signature matches one of the keys enrolled here.

Fingerprint defaults to the value derived from --pubkey-file via
the local ssh-keygen or gpg binary. Pass --fingerprint explicitly
to skip the local-tool dependency.

For SSH, --identity is required and must match the
allowed_signers principal the verifier will check against
(usually the user / agent email).`,
	Run: func(cmd *cobra.Command, args []string) {
		if enrollAgentUuid == "" || enrollKeyFormat == "" || enrollPubkeyFile == "" {
			fmt.Fprintln(os.Stderr, "--agent, --format, and --pubkey-file are required")
			os.Exit(1)
		}
		// The options first, before the file is opened.
		refusePrivateKey("--pubkey-file", enrollPubkeyFile)
		refusePrivateKey("--fingerprint", enrollFingerprint)
		refusePrivateKey("--identity", enrollKeyIdentity)
		pubKey, err := os.ReadFile(enrollPubkeyFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to read pubkey file: %v\n", err)
			os.Exit(1)
		}
		refusePrivateKey("--pubkey-file", string(pubKey))
		if bytes.IndexByte(pubKey, 0) >= 0 {
			refuseKeyInput("--pubkey-file", notPlainTextRefusal)
		}
		runEnrollkey(enrollAgentUuid, enrollKeyFormat,
			enrollPubkeyFile, string(pubKey), enrollFingerprint, enrollKeyIdentity)
	},
}

// refusePrivateKey ends the command when the text holds a private key.
func refusePrivateKey(option, text string) {
	for _, mark := range privateKeyMarks {
		if strings.Contains(text, mark) {
			refuseKeyInput(option, privateKeyRefusal)
		}
	}
}

// refuseKeyInput names the option and never prints its value.
func refuseKeyInput(option, reason string) {
	fmt.Fprintf(os.Stderr, "Error: %s %s %s\n", option, reason, publicKeyAdvice)
	os.Exit(1)
}

func runEnrollkey(ownerUuid, format, pubkeyFile, pubKey, fingerprint, identity string) {
	if fingerprint == "" {
		fp, err := deriveFingerprint(format, pubkeyFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Could not derive fingerprint locally: %v\n", err)
			fmt.Fprintln(os.Stderr, "Pass --fingerprint explicitly or install ssh-keygen / gpg.")
			os.Exit(1)
		}
		fingerprint = fp
	}
	// AGENT enrolment goes via the FREEFORM-auth'd programmatic mutation
	// — that's what lets an agent bootstrap its own signing key without
	// an operator JWT. The org is not sent: the server always uses the
	// org the calling key resolves to (AgentSigningKeyInput has no org
	// field). COMMITTER enrolment stays on the JWT-authenticated
	// `enrollSigningKey`, which is operator-only and not exposed here.
	const op = "enrollSigningKeyProgrammatic"
	const argName = "signingKey"
	query := rearm.EnrollSigningKeyProgrammatic_Operation
	input := map[string]interface{}{
		"format":      strings.ToUpper(format),
		"ownerType":   "AGENT",
		"ownerUuid":   ownerUuid,
		"fingerprint": fingerprint,
		"pubKey":      strings.TrimSpace(pubKey),
	}
	if identity != "" {
		input["identity"] = identity
	}
	variables := map[string]interface{}{argName: input}
	data, err := sendGraphQLRequest(query, variables)
	if err != nil {
		printRefusal(err)
		os.Exit(1)
	}
	emitJson(data[op])
}

func deriveFingerprint(format, pubkeyFile string) (string, error) {
	switch strings.ToUpper(format) {
	case "SSH":
		out, err := exec.Command("ssh-keygen", "-lf", pubkeyFile).Output()
		if err != nil {
			return "", fmt.Errorf("ssh-keygen -lf failed: %w", err)
		}
		// Output: <bits> SHA256:<fp> <comment> (<type>)
		parts := strings.Fields(string(out))
		if len(parts) < 2 {
			return "", fmt.Errorf("unexpected ssh-keygen output: %q", string(out))
		}
		return parts[1], nil
	case "GPG":
		var stdout bytes.Buffer
		cmd := exec.Command("gpg", "--batch", "--with-colons", "--show-keys", pubkeyFile)
		cmd.Stdout = &stdout
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("gpg --show-keys failed: %w", err)
		}
		for _, line := range strings.Split(stdout.String(), "\n") {
			if strings.HasPrefix(line, "fpr:") {
				cols := strings.Split(line, ":")
				if len(cols) > 9 && cols[9] != "" {
					return cols[9], nil
				}
			}
		}
		return "", fmt.Errorf("no fpr line in gpg --show-keys output")
	default:
		return "", fmt.Errorf("unsupported format for fingerprint derivation: %s", format)
	}
}

func init() {
	agentEnrollkeyCmd.PersistentFlags().StringVar(&enrollAgentUuid, "agent", "", "UUID of the agent — required")
	agentEnrollkeyCmd.PersistentFlags().StringVar(&enrollKeyFormat, "format", "", "Signature format: SSH or GPG — required")
	agentEnrollkeyCmd.PersistentFlags().StringVar(&enrollPubkeyFile, "pubkey-file", "", "Path to the public key (single-line SSH or ASCII-armoured GPG) — required")
	agentEnrollkeyCmd.PersistentFlags().StringVar(&enrollFingerprint, "fingerprint", "", "Override the auto-derived fingerprint")
	agentEnrollkeyCmd.PersistentFlags().StringVar(&enrollKeyIdentity, "identity", "", "Allowed-signers principal (required for SSH; e.g. email)")
	_ = agentEnrollkeyCmd.MarkPersistentFlagRequired("agent")
	_ = agentEnrollkeyCmd.MarkPersistentFlagRequired("format")
	_ = agentEnrollkeyCmd.MarkPersistentFlagRequired("pubkey-file")

	agentCmd.AddCommand(agentEnrollkeyCmd)
}
