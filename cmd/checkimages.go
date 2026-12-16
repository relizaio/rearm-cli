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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// devops checkimages (task TPF-382, design 3.3 to 3.8): every container image in rendered
// manifests must be one the image list holds, by digest. The command reads the manifests and the
// list and writes a result; in the passthrough form (for a Helm post-renderer) it also writes the
// bytes it read to stdout, after a pass only.

// CheckImagesFormat is the result format of devops checkimages.
type CheckImagesFormat string

const (
	CheckImagesFormatText CheckImagesFormat = "text"
	CheckImagesFormatJSON CheckImagesFormat = "json"
)

// CheckImagesStdout is what standard output carries.
type CheckImagesStdout int

const (
	// CheckImagesStdoutResult is the plain form: stdout carries the result (the zero value).
	CheckImagesStdoutResult CheckImagesStdout = iota
	// CheckImagesStdoutManifests is the passthrough form: stdout carries the input bytes after a
	// pass and no manifest otherwise; the result goes to the result file.
	CheckImagesStdoutManifests
)

// checkImagesListType is the type of a tag source file, parsed from TagSourceType.
type checkImagesListType string

const (
	checkImagesListTypeCycloneDx checkImagesListType = "cyclonedx"
	checkImagesListTypeText      checkImagesListType = "text"
)

// checkImagesListSource is where the image list came from; the result names it.
type checkImagesListSource string

const (
	checkImagesSourceTagSourceFile checkImagesListSource = "TAG_SOURCE_FILE"
	checkImagesSourceProduct       checkImagesListSource = "PRODUCT"
	checkImagesSourceInstance      checkImagesListSource = "INSTANCE"
	checkImagesSourceKeyInstance   checkImagesListSource = "KEY_INSTANCE"
)

// checkImagesReason is why one image or document fails; the set is closed for format version 1.
type checkImagesReason string

const (
	checkImagesReasonBadReference        checkImagesReason = "BAD_REFERENCE"
	checkImagesReasonNotInObom           checkImagesReason = "NOT_IN_OBOM"
	checkImagesReasonNoDigestInReference checkImagesReason = "NO_DIGEST_IN_REFERENCE"
	checkImagesReasonUnsupportedDigest   checkImagesReason = "UNSUPPORTED_DIGEST"
	checkImagesReasonObomHasNoDigest     checkImagesReason = "OBOM_HAS_NO_DIGEST"
	checkImagesReasonDigestMismatch      checkImagesReason = "DIGEST_MISMATCH"
	checkImagesReasonUnreadableDocument  checkImagesReason = "UNREADABLE_DOCUMENT"
)

const (
	checkImagesResultKind          = "IMAGE_CHECK"
	checkImagesFormatVersion       = 1
	checkImagesMaxFailuresListed   = 100
	checkImagesMaxObomDigests      = 5
	checkImagesBoundImage          = 256
	checkImagesBoundPath           = 200
	checkImagesBoundName           = 100
	checkImagesKeyIdPrefixInstance = "INSTANCE__"
	checkImagesKeyIdPrefixCluster  = "CLUSTER__"
)

// checkImagesResult is the verdict.
type checkImagesResult string

const (
	checkImagesResultPassed checkImagesResult = "PASSED"
	checkImagesResultFailed checkImagesResult = "FAILED"
)

// Exit codes of devops checkimages.
const (
	checkImagesExitPassed = 0 // every image read is in the list by digest
	checkImagesExitError  = 1 // could not run: input, list or result
	checkImagesExitUsage  = 2 // a flag of this command is missing or wrong
	checkImagesExitFailed = 3 // checked and refused; the result names every failure
)

var (
	checkImagesRendered    string
	checkImagesFormat      string
	checkImagesPassthrough bool
	checkImagesResultFile  string
)

// CheckImagesOptions are the inputs of one devops checkimages run. Rendered "-" means stdin.
type CheckImagesOptions struct {
	Rendered                                              string
	Format                                                CheckImagesFormat
	Stdout                                                CheckImagesStdout // CheckImagesStdoutResult (the zero value: plain form) or CheckImagesStdoutManifests (passthrough form)
	ResultFile                                            string            // passthrough form only: the file the result is written to
	TagSourceFile                                         string
	TagSourceType                                         string // "cyclonedx" or "text"
	Product, Version, Environment                         string
	Instance, InstanceURI, Revision, StateType, Namespace string
	ApiKeyId                                              string // the id only, to tell KEY_INSTANCE; never the secret
}

var checkImagesCmd = &cobra.Command{
	Use:   "checkimages",
	Args:  cobra.NoArgs,
	Short: "Check that every container image of rendered manifests is listed by ReARM, by digest",
	Long: `Reads rendered Kubernetes manifests (the output of helm template) and checks every image of the
lists containers, initContainers and ephemeralContainers, and every image volume, against the images
ReARM lists for an instance, a namespace or a product release, or against a tag source file. An
image passes only when the list holds its name and the rendered reference carries a digest the list
holds for that name. Name exactly one source of the list.

With --passthrough --resultfile <file> the bytes read are written to stdout unchanged after a pass,
and no manifest is written otherwise; the result goes to the file, which must not exist. This is the
form for a Helm post-renderer.

Exit codes: 0 passed; 3 failed (the result names every failing image); 2 a flag of this command is
missing or wrong; 1 the check could not run (the input or the list could not be read, the input
holds no document, or the input is over 67108864 bytes or 10000 documents).`,
	Run: func(cmd *cobra.Command, args []string) {
		stdoutForm := CheckImagesStdoutResult
		if checkImagesPassthrough {
			stdoutForm = CheckImagesStdoutManifests
		}
		code := RunCheckImages(CheckImagesOptions{
			Rendered:      checkImagesRendered,
			Format:        CheckImagesFormat(checkImagesFormat),
			Stdout:        stdoutForm,
			ResultFile:    checkImagesResultFile,
			TagSourceFile: tagSourceFile,
			TagSourceType: typeVal,
			Product:       product,
			Version:       version,
			Environment:   environment,
			Instance:      instance,
			InstanceURI:   instanceURI,
			Revision:      revision,
			StateType:     stateType,
			Namespace:     namespace,
			ApiKeyId:      apiKeyId,
		}, os.Stdin, os.Stdout, os.Stderr)
		if code != checkImagesExitPassed {
			os.Exit(code)
		}
	},
}

func init() {
	f := checkImagesCmd.PersistentFlags()
	f.StringVar(&checkImagesRendered, "rendered", "", "File with the rendered manifests, or - for standard input (required)")
	f.StringVar(&checkImagesFormat, "format", string(CheckImagesFormatText), "Result format: text or json")
	f.BoolVar(&checkImagesPassthrough, "passthrough", false, "After a pass, write the manifests to stdout exactly as they were read; needs --resultfile (for a Helm post-renderer)")
	f.StringVar(&checkImagesResultFile, "resultfile", "", "With --passthrough: the file the result is written to; it must not exist")
	// the list flags of replacetags: the same names, help texts and variables
	f.StringVar(&tagSourceFile, "tagsource", "", "Source file with tags (optional - specify either source file or instance id and revision)")
	f.StringVar(&typeVal, "type", "cyclonedx", "Type of source tags file: cyclonedx (default) or text")
	f.StringVar(&product, "product", "", "UUID, or unique name, of the product for which to generate tags, with --version or --env (optional)")
	f.StringVar(&version, "version", "", "Exact product version for which to generate tags (optional - with --product, either this or --env is required)")
	f.StringVar(&environment, "env", "", "With --product: use the latest product release approved for this environment (DEV, BUILD, TEST, SIT, UAT, PAT, STAGING, PRODUCTION); approvals are add-only (optional)")
	f.StringVar(&instance, "instance", "", "Instance UUID for which to generate tags (optional)")
	f.StringVar(&instanceURI, "instanceuri", "", "Instance URI for which to generate tags (optional)")
	f.StringVar(&revision, "revision", "", "Instance revision for which to generate tags (optional)")
	f.StringVar(&stateType, "statetype", "", "Instance state type: PLAN (approved/expected) or ACTUAL (currently deployed). Overrides revision-based state selection when set (optional, defaults to PLAN on backend)")
	f.StringVar(&namespace, "namespace", "", "Use to define specific namespace for replace tagging (optional)")

	devopsCmd.AddCommand(checkImagesCmd)
}

// RunCheckImages checks the rendered manifests against the list and writes the result; it
// returns the exit code. Its own errors go to stderr. In the plain form stdout carries the
// result or nothing. In the passthrough form stdout carries the input bytes after a pass and
// no manifest otherwise, and the result goes to the file opts.ResultFile.
func RunCheckImages(opts CheckImagesOptions, stdin io.Reader, stdout, stderr io.Writer) int {
	source, usage := checkImagesUsage(opts)
	if usage != "" {
		fmt.Fprintln(stderr, "Error: "+usage)
		return checkImagesExitUsage
	}
	input, err := readCheckImagesInput(opts.Rendered, stdin)
	if err != nil {
		return checkImagesCouldNotRun(stderr, err)
	}
	inputSha256 := sha256.Sum256(input)
	docs, err := parseCheckImagesInput(input)
	if err != nil {
		return checkImagesCouldNotRun(stderr, err)
	}
	list, err := readCheckImagesList(source, opts)
	if err != nil {
		return checkImagesCouldNotRun(stderr, err)
	}

	result := judgeCheckImages(docs, list)
	result.ListSource = source
	result.InputBytes = len(input)
	result.InputSha256 = hex.EncodeToString(inputSha256[:])
	out, err := renderCheckImagesResult(result, opts.Format)
	if err != nil {
		return checkImagesCouldNotRun(stderr, fmt.Errorf("cannot write the result: %v", err))
	}

	if opts.Stdout != CheckImagesStdoutManifests {
		if _, err := stdout.Write(out); err != nil {
			return checkImagesCouldNotRun(stderr, fmt.Errorf("cannot write the result: %v", err))
		}
		return checkImagesExitCode(result)
	}
	// passthrough form: the result file is complete before the first byte of the manifests leaves
	if err := writeCheckImagesResultFile(opts.ResultFile, out); err != nil {
		return checkImagesCouldNotRun(stderr, fmt.Errorf("cannot write the result file: %v", err))
	}
	if result.Result != checkImagesResultPassed {
		fmt.Fprintf(stderr, "Error: the image check failed (failed: %d); no manifest was passed on\n", result.Failed)
		return checkImagesExitFailed
	}
	if _, err := stdout.Write(input); err != nil {
		return checkImagesCouldNotRun(stderr, fmt.Errorf("cannot write the manifests: %v", err))
	}
	return checkImagesExitPassed
}

func checkImagesCouldNotRun(stderr io.Writer, err error) int {
	fmt.Fprintln(stderr, "Error: "+err.Error())
	return checkImagesExitError
}

func checkImagesExitCode(result checkImagesResultDocument) int {
	if result.Result == checkImagesResultPassed {
		return checkImagesExitPassed
	}
	return checkImagesExitFailed
}

// checkImagesUsage checks the flags in the order of design 3.3 and decides the list source; the
// second value is the usage error, empty when there is none.
func checkImagesUsage(o CheckImagesOptions) (checkImagesListSource, string) {
	if o.Rendered == "" {
		return "", "--rendered is required: a file of rendered manifests, or - for standard input"
	}
	if o.Format != CheckImagesFormatText && o.Format != CheckImagesFormatJSON {
		return "", "--format must be text or json"
	}
	named := 0
	for _, given := range []bool{o.TagSourceFile != "", o.Product != "", o.Instance != "" || o.InstanceURI != ""} {
		if given {
			named++
		}
	}
	if named > 1 {
		return "", "name one source of the image list: --tagsource, --product, or --instance / --instanceuri"
	}
	var source checkImagesListSource
	switch {
	case o.TagSourceFile != "":
		source = checkImagesSourceTagSourceFile
	case o.Product != "":
		source = checkImagesSourceProduct
	case o.Instance != "" || o.InstanceURI != "":
		source = checkImagesSourceInstance
	case strings.HasPrefix(o.ApiKeyId, checkImagesKeyIdPrefixInstance) || strings.HasPrefix(o.ApiKeyId, checkImagesKeyIdPrefixCluster):
		source = checkImagesSourceKeyInstance
	default:
		return "", "no source of the image list: give --tagsource, --product, --instance or --instanceuri, or use an instance or cluster API key"
	}
	listType := checkImagesListType(o.TagSourceType)
	if source == checkImagesSourceTagSourceFile && listType != checkImagesListTypeCycloneDx && listType != checkImagesListTypeText {
		return "", "--type must be cyclonedx or text"
	}
	if source == checkImagesSourceProduct && (o.Version != "") == (o.Environment != "") {
		return "", "--product needs --version or --env, not both"
	}
	if source != checkImagesSourceProduct && (o.Version != "" || o.Environment != "") {
		return "", "--env and --version need --product"
	}
	if o.Stdout == CheckImagesStdoutManifests && o.ResultFile == "" {
		return "", "--passthrough needs --resultfile: standard output carries the manifests, so the result needs a file"
	}
	if o.Stdout != CheckImagesStdoutManifests && o.ResultFile != "" {
		return "", "--resultfile is used with --passthrough only"
	}
	return source, ""
}

// readCheckImagesList reads the list from its one source. The server sources go through the
// fetch functions of replacetags as they are: a refused or failed call prints its line on stdout
// and exits 1 there.
func readCheckImagesList(source checkImagesListSource, o CheckImagesOptions) (*checkImagesList, error) {
	var b []byte
	switch source {
	case checkImagesSourceTagSourceFile:
		data, err := os.ReadFile(o.TagSourceFile)
		if err != nil {
			return nil, fmt.Errorf("cannot read the tag source file: %v", err)
		}
		if checkImagesListType(o.TagSourceType) == checkImagesListTypeText {
			return checkImagesListFromText(data), nil
		}
		b = data
	case checkImagesSourceProduct:
		b = getProductObomV1(o.Product, o.Environment, o.Version)
	default:
		b = getInstanceRevisionCycloneDxExportV1(o.ApiKeyId, o.Instance, o.Revision, o.InstanceURI, o.Namespace, o.StateType)
	}
	return checkImagesListFromCycloneDx(b)
}

// checkImagesResultDocument is the result, format version 1; the field order is the key order.
type checkImagesResultDocument struct {
	FormatVersion          int                   `json:"formatVersion"`
	Kind                   string                `json:"kind"`
	Result                 checkImagesResult     `json:"result"`
	ListSource             checkImagesListSource `json:"listSource"`
	InputBytes             int                   `json:"inputBytes"`
	InputSha256            string                `json:"inputSha256"`
	Documents              int                   `json:"documents"`
	Images                 int                   `json:"images"`
	ContainersWithoutImage int                   `json:"containersWithoutImage"`
	PatternsNotChecked     int                   `json:"patternsNotChecked"`
	ObomEntries            int                   `json:"obomEntries"`
	ObomEntriesUnusable    int                   `json:"obomEntriesUnusable"`
	Failed                 int                   `json:"failed"`
	FailuresListed         int                   `json:"failuresListed"`
	Failures               []checkImagesFailure  `json:"failures"`
}

// checkImagesFailure is one listed failure; every text in it is bounded.
type checkImagesFailure struct {
	Reason          checkImagesReason `json:"reason"`
	Image           string            `json:"image"`
	ObomDigests     []string          `json:"obomDigests"`
	Document        int               `json:"document"`
	ObjectKind      string            `json:"objectKind"`
	ObjectNamespace string            `json:"objectNamespace"`
	ObjectName      string            `json:"objectName"`
	Path            string            `json:"path"`
	Container       string            `json:"container"`
}

// judgeCheckImages walks every document and judges every image field (design 3.7).
func judgeCheckImages(docs []checkImagesDocument, list *checkImagesList) checkImagesResultDocument {
	r := checkImagesResultDocument{
		FormatVersion: checkImagesFormatVersion,
		Kind:          checkImagesResultKind,
		Documents:     len(docs),
		ObomEntries:   list.entries,
		Failures:      []checkImagesFailure{},
	}
	r.ObomEntriesUnusable = list.unusable
	for _, doc := range docs {
		if doc.unreadable {
			r.addFailure(checkImagesFailure{Reason: checkImagesReasonUnreadableDocument, ObomDigests: []string{}, Document: doc.number})
			continue
		}
		var w checkImagesWalk
		w.walk(doc.root, "", nil)
		r.ContainersWithoutImage += w.containersWithoutImage
		r.PatternsNotChecked += w.patternsNotChecked
		for _, field := range w.fields {
			r.Images++
			reason, digests, passed := judgeCheckImagesImage(field.image, list)
			if passed {
				continue
			}
			failure := checkImagesFailure{
				Reason:      reason,
				Image:       boundText(field.image, checkImagesBoundImage),
				ObomDigests: digests,
				Document:    doc.number,
				Path:        boundText(field.path, checkImagesBoundPath),
				Container:   boundText(field.container, checkImagesBoundName),
			}
			if field.object != nil {
				failure.ObjectKind = boundText(field.object.kind, checkImagesBoundName)
				failure.ObjectNamespace = boundText(field.object.namespace, checkImagesBoundName)
				failure.ObjectName = boundText(field.object.name, checkImagesBoundName)
			}
			r.addFailure(failure)
		}
	}
	r.FailuresListed = len(r.Failures)
	if r.Failed == 0 {
		r.Result = checkImagesResultPassed
	} else {
		r.Result = checkImagesResultFailed
	}
	return r
}

// addFailure counts every failure and lists the first 100.
func (r *checkImagesResultDocument) addFailure(f checkImagesFailure) {
	r.Failed++
	if len(r.Failures) < checkImagesMaxFailuresListed {
		r.Failures = append(r.Failures, f)
	}
}

// judgeCheckImagesImage gives the first reason that applies, in the order of design 3.7, and the
// list's digests for the name where the reason shows them.
func judgeCheckImagesImage(image string, list *checkImagesList) (checkImagesReason, []string, bool) {
	ref, ok := ParseImageReference(image)
	if !ok {
		return checkImagesReasonBadReference, []string{}, false
	}
	if !list.listed(ref.Name) {
		return checkImagesReasonNotInObom, []string{}, false
	}
	shown := list.sortedDigests(ref.Name)
	if len(shown) > checkImagesMaxObomDigests {
		shown = shown[:checkImagesMaxObomDigests]
	}
	switch {
	case ref.Digest == "":
		return checkImagesReasonNoDigestInReference, shown, false
	case !isCheckImagesDigest(ref.Digest):
		return checkImagesReasonUnsupportedDigest, shown, false
	case len(shown) == 0:
		return checkImagesReasonObomHasNoDigest, []string{}, false
	case !list.hasDigest(ref.Name, ref.Digest):
		return checkImagesReasonDigestMismatch, shown, false
	}
	return "", nil, true
}

// boundText cuts s to max bytes, replaces every byte outside 0x20-0x7E with ?, and appends ...
// when it cut.
func boundText(s string, max int) string {
	cut := len(s) > max
	if cut {
		s = s[:max]
	}
	b := []byte(s)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	if cut {
		return string(b) + "..."
	}
	return string(b)
}

// renderCheckImagesResult writes the result in the chosen form, ending with a line break.
func renderCheckImagesResult(r checkImagesResultDocument, format CheckImagesFormat) ([]byte, error) {
	if format == CheckImagesFormatJSON {
		// json.Marshal keeps its HTML escaping: < > & leave as < > & (design D21)
		b, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		return append(b, '\n'), nil
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Image check %s: images %d, failed %d, documents %d, containers without image %d, patterns not checked %d, OBOM entries %d (unusable %d), list source %s\n",
		r.Result, r.Images, r.Failed, r.Documents, r.ContainersWithoutImage, r.PatternsNotChecked, r.ObomEntries, r.ObomEntriesUnusable, r.ListSource)
	for _, f := range r.Failures {
		if f.Reason == checkImagesReasonUnreadableDocument {
			fmt.Fprintf(&sb, "FAILED %s document %d\n", f.Reason, f.Document)
			continue
		}
		fmt.Fprintf(&sb, "FAILED %s image %q at %s %q namespace %q container %q (document %d, %s)",
			f.Reason, f.Image, f.ObjectKind, f.ObjectName, f.ObjectNamespace, f.Container, f.Document, f.Path)
		if len(f.ObomDigests) > 0 {
			sb.WriteString("; OBOM digests: " + strings.Join(f.ObomDigests, ", "))
		}
		sb.WriteString("\n")
	}
	if r.Failed > r.FailuresListed {
		fmt.Fprintf(&sb, "... and %d more failures not listed\n", r.Failed-r.FailuresListed)
	}
	return []byte(sb.String()), nil
}

// writeCheckImagesResultFile creates the result file new (mode 0600) and writes it in one write;
// an existing path is never truncated, followed or replaced. A file this run created and could
// not complete is removed, so a file found after a run is a whole result of that run.
func writeCheckImagesResultFile(path string, out []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(out)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}
