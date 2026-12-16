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

package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// rearm devops checkimages (task TPF-382, design 4.1, tests T-4700 to T-4733 and T-4734). Rig R
// is cmd.RunCheckImages in process; rig X runs the test binary again as a child that calls
// cmd.Execute(); rig U calls cmd.ParseImageReference. Every expectation is written out.

const ciFixtures = "checkimages"

// ciD is the test digest: sha256: and the character x 64 times.
func ciD(x string) string { return "sha256:" + strings.Repeat(x, 64) }

func ciPath(name string) string { return filepath.Join(ciFixtures, name) }

func ciRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(ciPath(name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type ciRun struct {
	code           int
	stdout, stderr string
}

// ciOpts: the main list fixture as a CycloneDX tag source file.
func ciOpts(rendered string, format cmd.CheckImagesFormat) cmd.CheckImagesOptions {
	return cmd.CheckImagesOptions{
		Rendered:      rendered,
		Format:        format,
		TagSourceFile: ciPath("obom.cdx.json"),
		TagSourceType: "cyclonedx",
	}
}

func ciRunWith(opts cmd.CheckImagesOptions, stdin []byte) ciRun {
	var stdout, stderr bytes.Buffer
	code := cmd.RunCheckImages(opts, bytes.NewReader(stdin), &stdout, &stderr)
	return ciRun{code, stdout.String(), stderr.String()}
}

// ciStdin runs the input on standard input with the main list.
func ciStdin(input string, format cmd.CheckImagesFormat) ciRun {
	return ciRunWith(ciOpts("-", format), []byte(input))
}

// ciL is the first line of the text form with the main list (design 4.1, L).
func ciL(result string, images, failed, documents, without int) string {
	return fmt.Sprintf("Image check %s: images %d, failed %d, documents %d, containers without image %d, patterns not checked 0, OBOM entries 7 (unusable 1), list source TAG_SOURCE_FILE",
		result, images, failed, documents, without)
}

// ciInputKeys is "inputBytes":B,"inputSha256":"H" for the input, worked out here with len and
// crypto/sha256, not by the code under test.
func ciInputKeys(input []byte) string {
	sum := sha256.Sum256(input)
	return fmt.Sprintf(`"inputBytes":%d,"inputSha256":"%s"`, len(input), hex.EncodeToString(sum[:]))
}

type ciFailure struct {
	Reason          string   `json:"reason"`
	Image           string   `json:"image"`
	ObomDigests     []string `json:"obomDigests"`
	Document        int      `json:"document"`
	ObjectKind      string   `json:"objectKind"`
	ObjectNamespace string   `json:"objectNamespace"`
	ObjectName      string   `json:"objectName"`
	Path            string   `json:"path"`
	Container       string   `json:"container"`
}

type ciDoc struct {
	FormatVersion          int         `json:"formatVersion"`
	Kind                   string      `json:"kind"`
	Result                 string      `json:"result"`
	ListSource             string      `json:"listSource"`
	InputBytes             int         `json:"inputBytes"`
	InputSha256            string      `json:"inputSha256"`
	Documents              int         `json:"documents"`
	Images                 int         `json:"images"`
	ContainersWithoutImage int         `json:"containersWithoutImage"`
	PatternsNotChecked     int         `json:"patternsNotChecked"`
	ObomEntries            int         `json:"obomEntries"`
	ObomEntriesUnusable    int         `json:"obomEntriesUnusable"`
	Failed                 int         `json:"failed"`
	FailuresListed         int         `json:"failuresListed"`
	Failures               []ciFailure `json:"failures"`
}

func ciDecode(t *testing.T, stdout string) ciDoc {
	t.Helper()
	var d ciDoc
	if err := json.Unmarshal([]byte(stdout), &d); err != nil {
		t.Fatalf("stdout is not the JSON document: %v\n%s", err, stdout)
	}
	return d
}

func ciWant(t *testing.T, what string, r ciRun, code int, stdout, stderr string) {
	t.Helper()
	if r.code != code || r.stdout != stdout || r.stderr != stderr {
		t.Fatalf("%s:\nwant exit %d, stdout %q, stderr %q\ngot  exit %d, stdout %q, stderr %q", what, code, stdout, stderr, r.code, r.stdout, r.stderr)
	}
}

// ciPod is one Pod with one container per image (named c0, c1, ...).
func ciPod(name string, images ...string) string {
	var b strings.Builder
	b.WriteString("apiVersion: v1\nkind: Pod\nmetadata:\n  name: " + name + "\nspec:\n  containers:\n")
	for i, image := range images {
		fmt.Fprintf(&b, "  - name: c%d\n    image: %q\n", i, image)
	}
	return b.String()
}

// T-4700: every image known by digest passes; init, ephemeral, CronJob and a custom resource are
// read; docker.io and library forms, the port, another tag, the second digest of one name; text is
// not parsed; an empty document is not counted.
func TestCheckImagesPassJSON(t *testing.T) {
	input := ciRead(t, "pass.yaml")
	r := ciRunWith(ciOpts(ciPath("pass.yaml"), cmd.CheckImagesFormatJSON), nil)
	ciWant(t, "pass.yaml", r, 0,
		`{"formatVersion":1,"kind":"IMAGE_CHECK","result":"PASSED","listSource":"TAG_SOURCE_FILE",`+ciInputKeys(input)+`,"documents":5,"images":7,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":0,"failuresListed":0,"failures":[]}`+"\n", "")
}

// T-4701: the text form; standard input is the same input.
func TestCheckImagesPassTextFromFileAndStdin(t *testing.T) {
	want := ciL("PASSED", 7, 0, 5, 0) + "\n"
	ciWant(t, "file", ciRunWith(ciOpts(ciPath("pass.yaml"), cmd.CheckImagesFormatText), nil), 0, want, "")
	ciWant(t, "stdin", ciStdin(string(ciRead(t, "pass.yaml")), cmd.CheckImagesFormatText), 0, want, "")
}

// T-4702: one unknown image fails and is named; the JSON document, key by key.
func TestCheckImagesOneUnknownJSON(t *testing.T) {
	input := ciRead(t, "one-unknown.yaml")
	r := ciRunWith(ciOpts(ciPath("one-unknown.yaml"), cmd.CheckImagesFormatJSON), nil)
	ciWant(t, "one-unknown.yaml", r, 3, ciOneUnknownDocument(input, "TAG_SOURCE_FILE"), "")
}

func ciOneUnknownDocument(input []byte, listSource string) string {
	return `{"formatVersion":1,"kind":"IMAGE_CHECK","result":"FAILED","listSource":"` + listSource + `",` + ciInputKeys(input) + `,"documents":1,"images":2,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":1,"failuresListed":1,"failures":[{"reason":"NOT_IN_OBOM","image":"docker.io/library/busybox:1.36","obomDigests":[],"document":1,"objectKind":"Deployment","objectNamespace":"shop","objectName":"web","path":"spec.template.spec.initContainers[0]","container":"wait"}]}` + "\n"
}

func ciPassDocument(input []byte) string {
	return `{"formatVersion":1,"kind":"IMAGE_CHECK","result":"PASSED","listSource":"TAG_SOURCE_FILE",` + ciInputKeys(input) + `,"documents":5,"images":7,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":0,"failuresListed":0,"failures":[]}` + "\n"
}

// T-4703: a known name with a tag only fails; the digests of the name are shown.
func TestCheckImagesKnownNameWithTagOnly(t *testing.T) {
	r := ciStdin(ciPod("p", "redis:6.2.4"), cmd.CheckImagesFormatText)
	ciWant(t, "tag only", r, 3, ciL("FAILED", 1, 1, 1, 0)+"\n"+
		`FAILED NO_DIGEST_IN_REFERENCE image "redis:6.2.4" at Pod "p" namespace "" container "c0" (document 1, spec.containers[0]); OBOM digests: `+ciD("c")+"\n", "")
}

// T-4704: a known name with another digest fails; either listed digest passes (D10).
func TestCheckImagesDigestMismatchAndEitherListedDigest(t *testing.T) {
	api := "registry.example.com/team/api@"
	r := ciStdin(ciPod("p", api+ciD("a"), api+ciD("e"), api+ciD("0")), cmd.CheckImagesFormatJSON)
	if r.code != 3 || r.stderr != "" {
		t.Fatalf("want exit 3, got %d %q", r.code, r.stderr)
	}
	d := ciDecode(t, r.stdout)
	if d.Images != 3 || d.Failed != 1 || len(d.Failures) != 1 {
		t.Fatalf("want images 3 and one failure, got %+v", d)
	}
	f := d.Failures[0]
	if f.Reason != "DIGEST_MISMATCH" || f.Path != "spec.containers[2]" || !reflect.DeepEqual(f.ObomDigests, []string{ciD("a"), ciD("e")}) {
		t.Fatalf("got %+v", f)
	}
}

// T-4705: every failure is named, not the first only; each of the six image reasons; the order; a
// container without an image is counted and not failed.
func TestCheckImagesEveryReasonNamedInOrder(t *testing.T) {
	r := ciRunWith(ciOpts(ciPath("fail.yaml"), cmd.CheckImagesFormatJSON), nil)
	if r.code != 3 || r.stderr != "" {
		t.Fatalf("want exit 3, got %d %q", r.code, r.stderr)
	}
	d := ciDecode(t, r.stdout)
	if d.Documents != 4 || d.Images != 9 || d.ContainersWithoutImage != 1 || d.Failed != 7 || d.FailuresListed != 7 {
		t.Fatalf("counts: %+v", d)
	}
	sha512 := "registry.example.com/team/api@sha512:" + strings.Repeat("f", 128)
	want := []struct {
		reason, image string
		document      int
		path          string
		digests       []string
	}{
		{"NO_DIGEST_IN_REFERENCE", "redis:6.2.4", 1, "spec.template.spec.containers[1]", []string{ciD("c")}},
		{"NOT_IN_OBOM", "docker.io/library/busybox:1.36", 1, "spec.template.spec.containers[2]", []string{}},
		{"DIGEST_MISMATCH", "registry.example.com:5000/tools/migrate@" + ciD("0"), 1, "spec.template.spec.initContainers[0]", []string{ciD("d")}},
		{"OBOM_HAS_NO_DIGEST", "registry.example.com/team/nodigest:0.1@" + ciD("a"), 2, "spec.template.spec.containers[0]", []string{}},
		{"UNSUPPORTED_DIGEST", sha512, 3, "spec.template.spec.containers[0]", []string{ciD("a"), ciD("e")}},
		{"BAD_REFERENCE", "{{ .Values.seed.image }}", 3, "spec.template.spec.containers[1]", []string{}},
		{"BAD_REFERENCE", "", 3, "spec.template.spec.containers[2]", []string{}},
	}
	for i, w := range want {
		f := d.Failures[i]
		if f.Reason != w.reason || f.Image != w.image || f.Document != w.document || f.Path != w.path || !reflect.DeepEqual(f.ObomDigests, w.digests) || f.ObjectNamespace != "shop" {
			t.Fatalf("failure %d: want %+v, got %+v", i, w, f)
		}
	}

	text := ciRunWith(ciOpts(ciPath("fail.yaml"), cmd.CheckImagesFormatText), nil)
	lines := strings.Split(strings.TrimSuffix(text.stdout, "\n"), "\n")
	if text.code != 3 || len(lines) != 8 || lines[0] != ciL("FAILED", 9, 7, 4, 1) {
		t.Fatalf("text form: exit %d, %q", text.code, text.stdout)
	}
	if lines[3] != `FAILED DIGEST_MISMATCH image "registry.example.com:5000/tools/migrate@`+ciD("0")+`" at Deployment "web" namespace "shop" container "migrate" (document 1, spec.template.spec.initContainers[0]); OBOM digests: `+ciD("d") {
		t.Fatalf("fourth line: %q", lines[3])
	}
}

// T-4706: the walk reaches every kind without a kind table; the object is the nearest one with
// apiVersion and kind; image volumes.
func TestCheckImagesEveryKindIsWalked(t *testing.T) {
	r := ciRunWith(ciOpts(ciPath("kinds.yaml"), cmd.CheckImagesFormatJSON), nil)
	if r.code != 3 {
		t.Fatalf("want exit 3, got %d %q", r.code, r.stderr)
	}
	d := ciDecode(t, r.stdout)
	if d.Failed != 13 || len(d.Failures) != 13 {
		t.Fatalf("want 13 failures, got %+v", d)
	}
	tpl := "spec.template.spec.containers[0]"
	want := []struct{ kind, name, path, container, image string }{
		{"Pod", "pod", "spec.containers[0]", "c", "unlisted/pod:1"},
		{"Deployment", "deployment", tpl, "c", "unlisted/deployment:1"},
		{"StatefulSet", "statefulset", tpl, "c", "unlisted/statefulset:1"},
		{"DaemonSet", "daemonset", tpl, "c", "unlisted/daemonset:1"},
		{"ReplicaSet", "replicaset", tpl, "c", "unlisted/replicaset:1"},
		{"ReplicationController", "replicationcontroller", tpl, "c", "unlisted/replicationcontroller:1"},
		{"Job", "job", tpl, "c", "unlisted/job:1"},
		{"CronJob", "cronjob", "spec.jobTemplate.spec.template.spec.containers[0]", "c", "unlisted/cronjob:1"},
		{"PodTemplate", "podtemplate", "template.spec.containers[0]", "c", "unlisted/podtemplate:1"},
		{"Pod", "list-item-0", "items[0].spec.containers[0]", "c", "unlisted/pod:1"},
		{"Pod", "list-item-1", "items[1].spec.containers[0]", "c", "unlisted/pod:1"},
		{"Widget", "widget", tpl, "c", "unlisted/widget:1"},
		{"Pod", "pod-with-volume", "spec.volumes[0].image", "data", "unlisted/volume:1"},
	}
	for i, w := range want {
		f := d.Failures[i]
		if f.ObjectKind != w.kind || f.ObjectName != w.name || f.Path != w.path || f.Container != w.container || f.Image != w.image || f.Reason != "NOT_IN_OBOM" {
			t.Fatalf("failure %d: want %+v, got %+v", i, w, f)
		}
	}
}

// T-4707: only the four lists are read (the limits of design 3.4 are real and pinned).
func TestCheckImagesOtherFieldsAreNotRead(t *testing.T) {
	r := ciRunWith(ciOpts(ciPath("not-read.yaml"), cmd.CheckImagesFormatJSON), nil)
	d := ciDecode(t, r.stdout)
	if r.code != 0 || d.Images != 1 || d.Failed != 0 {
		t.Fatalf("want exit 0, images 1, failed 0; got %d %+v", r.code, d)
	}
}

// T-4708: documents without any image pass and say so (D12).
func TestCheckImagesDocumentsWithoutImagesPass(t *testing.T) {
	cm := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\ndata:\n  k: v\n"
	ciWant(t, "two ConfigMaps", ciStdin(cm+"---\n"+cm, cmd.CheckImagesFormatText), 0, ciL("PASSED", 0, 0, 2, 0)+"\n", "")
	r := ciStdin(cm, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 0 || d.Result != "PASSED" || d.Documents != 1 || d.Images != 0 || d.Failed != 0 {
		t.Fatalf("one ConfigMap: %d %+v", r.code, d)
	}
}

// T-4709: never passes on what it could not read; the run goes on; a bare separator with a
// comment is a separator; no parser text and no manifest content is printed.
func TestCheckImagesUnreadableDocuments(t *testing.T) {
	listed := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\nspec:\n  template:\n    spec:\n      containers:\n      - name: api\n        image: registry.example.com/team/api@" + ciD("a") + "\n"
	secret := "apiVersion: v1\nkind: Secret\nmetadata:\n  name: s\nstringData:\n  token: MARKER-382\n"
	for _, c := range []struct {
		name     string
		input    string
		document int // 0: the input passes
	}{
		{"unbalanced brackets", listed + "---\nkey: [MARKER-382, {a: \n---\n" + secret, 2},
		{"a list as root", listed + "---\n- MARKER-382\n- b\n---\n" + secret, 2},
		{"after ---x", listed + "---\n" + secret + "---x\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: MARKER-382\n", 3},
		{"after a bare separator with a comment", listed + "--- # note\n" + secret, 0},
	} {
		for _, format := range []cmd.CheckImagesFormat{cmd.CheckImagesFormatJSON, cmd.CheckImagesFormatText} {
			r := ciStdin(c.input, format)
			if strings.Contains(r.stdout+r.stderr, "MARKER-382") {
				t.Fatalf("%s (%s): the manifest content leaked: %q %q", c.name, format, r.stdout, r.stderr)
			}
			if c.document == 0 {
				if r.code != 0 {
					t.Fatalf("%s (%s): want exit 0, got %d %q", c.name, format, r.code, r.stdout)
				}
				continue
			}
			if r.code != 3 || r.stderr != "" {
				t.Fatalf("%s (%s): want exit 3, got %d %q", c.name, format, r.code, r.stderr)
			}
			if format == cmd.CheckImagesFormatText {
				if !strings.Contains(r.stdout, fmt.Sprintf("\nFAILED UNREADABLE_DOCUMENT document %d\n", c.document)) {
					t.Fatalf("%s: text form %q", c.name, r.stdout)
				}
				continue
			}
			d := ciDecode(t, r.stdout)
			want := ciFailure{Reason: "UNREADABLE_DOCUMENT", ObomDigests: []string{}, Document: c.document}
			if d.Failed != 1 || d.Images != 1 || len(d.Failures) != 1 || !reflect.DeepEqual(d.Failures[0], want) {
				t.Fatalf("%s: %+v", c.name, d)
			}
		}
	}
}

// T-4710: design 3.6, rule by rule.
func TestCheckImagesParseImageReference(t *testing.T) {
	redis := "docker.io/library/redis"
	for _, c := range []struct{ in, name, tag, digest string }{
		{"nginx", "docker.io/library/nginx", "", ""},
		{"nginx:1.25", "docker.io/library/nginx", "1.25", ""},
		{"redis@" + ciD("c"), redis, "", ciD("c")},
		{"docker.io/redis:6.2.4@" + ciD("c"), redis, "6.2.4", ciD("c")},
		{"docker.io/library/redis", redis, "", ""},
		{"index.docker.io/library/redis", redis, "", ""},
		{"DOCKER.IO/library/redis", redis, "", ""},
		{"taleodor/mafia-express:21.08.3", "docker.io/taleodor/mafia-express", "21.08.3", ""},
		{"a/b/c", "docker.io/a/b/c", "", ""},
		{"registry.example.com:5000/tools/migrate:2.0", "registry.example.com:5000/tools/migrate", "2.0", ""},
		{"localhost/x", "localhost/x", "", ""},
		{"localhost:5000/x:1", "localhost:5000/x", "1", ""},
		{"Registry.Example.com/team/api", "registry.example.com/team/api", "", ""},
		{"a_b/c__d/e-f.g", "docker.io/a_b/c__d/e-f.g", "", ""},
		{"x/y@sha512:abc", "docker.io/x/y", "", "sha512:abc"},
	} {
		ref, ok := cmd.ParseImageReference(c.in)
		if !ok || ref != (cmd.ImageReference{Name: c.name, Tag: c.tag, Digest: c.digest}) {
			t.Fatalf("%q: want (%s, %s, %s), got %v %+v", c.in, c.name, c.tag, c.digest, ok, ref)
		}
	}
	for _, in := range []string{
		"", " nginx", "nginx ", "nginx:", "nginx@", "@" + ciD("a"), "a@b@c", "nginx:1:2", "nginx:-1",
		"team/Api", "a//b", "/a", "a/", "x/y:tag/z", "registry.example.com:port/x",
		"{{ .Values.image }}", "$RELIZA{PROPERTY.image}", "nginx\n", "caf\xc3\xa9/x", strings.Repeat("a", 513),
	} {
		if ref, ok := cmd.ParseImageReference(in); ok {
			t.Fatalf("%q: want refused, got %+v", in, ref)
		}
	}
}

// T-4711: both sides get the same normalisation; the tag is not compared; the path and the digest
// are exact.
func TestCheckImagesSameNormalisationOnBothSides(t *testing.T) {
	list := filepath.Join(t.TempDir(), "list.txt")
	if err := os.WriteFile(list, []byte("redis:6@"+ciD("c")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.TagSourceFile, opts.TagSourceType = list, "text"
	r := ciRunWith(opts, []byte(ciPod("p", "docker.io/library/redis@"+ciD("c"), "index.docker.io/library/redis:9@"+ciD("c"),
		"DOCKER.IO/redis@"+ciD("c"), "docker.io/Library/redis@"+ciD("c"), "redis:6@sha256:"+strings.Repeat("C", 64))))
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Images != 5 || d.Failed != 2 {
		t.Fatalf("got %d %+v", r.code, d)
	}
	if f := d.Failures[0]; f.Reason != "BAD_REFERENCE" || f.Path != "spec.containers[3]" {
		t.Fatalf("first failure %+v", f)
	}
	if f := d.Failures[1]; f.Reason != "UNSUPPORTED_DIGEST" || f.Path != "spec.containers[4]" || !reflect.DeepEqual(f.ObomDigests, []string{ciD("c")}) {
		t.Fatalf("second failure %+v", f)
	}
}

// T-4712: design 3.5; a port is never folded; an empty list is a list, no list is not (D12).
func TestCheckImagesListEntries(t *testing.T) {
	cm := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"
	for _, c := range []struct {
		name, list, input string // list empty: the main fixture
		code              int
		reason            string
		obomEntries       int
	}{
		{"purl with repository_url",
			`{"components":[{"type":"container","name":"migrate","purl":"pkg:docker/tools/migrate@` + ciD("d") + `?repository_url=registry.example.com:5000"}]}`,
			ciPod("p", "registry.example.com:5000/tools/migrate@"+ciD("d")), 0, "", 1},
		{"an upper-case hash is no digest",
			`{"components":[{"type":"container","name":"registry.example.com/team/api","hashes":[{"alg":"SHA-256","content":"` + strings.Repeat("A", 64) + `"}]}]}`,
			ciPod("p", "registry.example.com/team/api@"+ciD("a")), 3, "OBOM_HAS_NO_DIGEST", 1},
		{"the digest of the name",
			`{"components":[{"type":"container","name":"registry.example.com/team/api:1.4.0@` + ciD("a") + `"}]}`,
			ciPod("p", "registry.example.com/team/api@"+ciD("a")), 0, "", 1},
		{"a port is another name", "", ciPod("p", "registry.example.com:443/team/api@"+ciD("a")), 3, "NOT_IN_OBOM", 7},
		{"an empty list with an image", `{"components":[]}`, ciPod("p", "redis@"+ciD("c")), 3, "NOT_IN_OBOM", 0},
		{"an empty list without an image", `{"components":[]}`, cm, 0, "", 0},
	} {
		opts := ciOpts("-", cmd.CheckImagesFormatJSON)
		if c.list != "" {
			opts.TagSourceFile = filepath.Join(t.TempDir(), "list.json")
			if err := os.WriteFile(opts.TagSourceFile, []byte(c.list), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r := ciRunWith(opts, []byte(c.input))
		d := ciDecode(t, r.stdout)
		if r.code != c.code || d.ObomEntries != c.obomEntries {
			t.Fatalf("%s: want exit %d and %d entries, got %d %+v", c.name, c.code, c.obomEntries, r.code, d)
		}
		if c.reason != "" && (len(d.Failures) != 1 || d.Failures[0].Reason != c.reason) {
			t.Fatalf("%s: want %s, got %+v", c.name, c.reason, d.Failures)
		}
	}
	for _, list := range []string{`{}`, `not json`} {
		opts := ciOpts("-", cmd.CheckImagesFormatJSON)
		opts.TagSourceFile = filepath.Join(t.TempDir(), "list.json")
		if err := os.WriteFile(opts.TagSourceFile, []byte(list), 0o600); err != nil {
			t.Fatal(err)
		}
		ciWant(t, list, ciRunWith(opts, []byte(ciPod("p", "redis@"+ciD("c")))), 1, "", "Error: the image list is not a CycloneDX document with a components array\n")
	}
}

// T-4713: the text type; an entry without a digest never passes an image.
func TestCheckImagesTextList(t *testing.T) {
	list := filepath.Join(t.TempDir(), "list.txt")
	text := "registry.example.com/team/api@" + ciD("a") + "\n\n  redis@" + ciD("c") + "\r\nregistry.example.com/team/nodigest:0.1\nnot a reference\n"
	if err := os.WriteFile(list, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.TagSourceFile, opts.TagSourceType = list, "text"
	r := ciRunWith(opts, []byte(ciPod("p", "registry.example.com/team/api@"+ciD("a"), "redis@"+ciD("c"), "registry.example.com/team/nodigest:0.1@"+ciD("a"))))
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.ObomEntries != 4 || d.ObomEntriesUnusable != 1 || d.Failed != 1 ||
		d.Failures[0].Reason != "OBOM_HAS_NO_DIGEST" || d.Failures[0].Path != "spec.containers[2]" {
		t.Fatalf("got %d %+v", r.code, d)
	}
}

// T-4714: the usage errors and their order (the two of the passthrough form are T-4731).
func TestCheckImagesUsageErrors(t *testing.T) {
	pass := ciPath("pass.yaml")
	for _, c := range []struct {
		opts cmd.CheckImagesOptions
		line string
	}{
		{cmd.CheckImagesOptions{Format: "text", TagSourceFile: "x", TagSourceType: "cyclonedx"},
			"Error: --rendered is required: a file of rendered manifests, or - for standard input"},
		{cmd.CheckImagesOptions{Rendered: pass, Format: "JSON", TagSourceFile: "x", TagSourceType: "cyclonedx"},
			"Error: --format must be text or json"},
		{cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", TagSourceType: "cyclonedx", Product: "shop", Version: "1"},
			"Error: name one source of the image list: --tagsource, --product, or --instance / --instanceuri"},
		{cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx"},
			"Error: no source of the image list: give --tagsource, --product, --instance or --instanceuri, or use an instance or cluster API key"},
		{cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", TagSourceType: "xml"},
			"Error: --type must be cyclonedx or text"},
		{cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceType: "cyclonedx", Product: "shop"},
			"Error: --product needs --version or --env, not both"},
		{cmd.CheckImagesOptions{Rendered: pass, Format: "text", TagSourceFile: "x", TagSourceType: "cyclonedx", Environment: "PRODUCTION"},
			"Error: --env and --version need --product"},
	} {
		ciWant(t, c.line, ciRunWith(c.opts, nil), 2, "", c.line+"\n")
	}
}

// T-4715: could not run is not a verdict; the limits.
func TestCheckImagesCouldNotRun(t *testing.T) {
	for _, c := range []struct {
		name     string
		rendered string
		stdin    []byte
		tags     string
		prefix   string
		exact    bool
	}{
		{"a missing file", filepath.Join(t.TempDir(), "missing.yaml"), nil, "", "Error: cannot read the rendered manifests: ", false},
		{"a directory", t.TempDir(), nil, "", "Error: cannot read the rendered manifests: ", false},
		{"over 64 MiB", "-", bytes.Repeat([]byte("#"), 67108865), "", "Error: the rendered manifests are larger than 67108864 bytes\n", true},
		{"over 10000 documents", "-", []byte(strings.Repeat("a: 1\n---\n", 10000) + "a: 1\n"), "", "Error: the rendered manifests hold more than 10000 documents\n", true},
		{"a missing tag source file", ciPath("pass.yaml"), nil, filepath.Join(t.TempDir(), "missing.json"), "Error: cannot read the tag source file: ", false},
	} {
		opts := ciOpts(c.rendered, cmd.CheckImagesFormatJSON)
		if c.tags != "" {
			opts.TagSourceFile = c.tags
		}
		r := ciRunWith(opts, c.stdin)
		ok := r.code == 1 && r.stdout == "" && strings.HasPrefix(r.stderr, c.prefix) && strings.Count(r.stderr, "\n") == 1
		if c.exact {
			ok = ok && r.stderr == c.prefix
		}
		if !ok {
			t.Fatalf("%s: got %d %q %q", c.name, r.code, r.stdout, r.stderr)
		}
	}
}

// T-4716: the bounds of design 3.8; boundText before the encoder; the encoder's HTML escaping is on
// (D21) and the text form has none; a chart cannot forge a result line or break the document.
func TestCheckImagesBoundsAndEscaping(t *testing.T) {
	name := strings.Repeat("n", 150)
	input := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: " + name + "\nspec:\n  containers:\n" +
		"  - name: c1\n    image: \"evil\\nFAILED NOT_IN_OBOM image \\\"x\\\"\"\n" +
		"  - name: c2\n    image: \"<script>&\\t" + "\xc3\xa9" + "\"\n" +
		"  - name: c3\n    image: " + strings.Repeat("a", 1000) + "\n"
	n := strings.Repeat("n", 100) + "..."
	a := strings.Repeat("a", 256) + "..."
	bs := "\\"
	f1 := `{"reason":"BAD_REFERENCE","image":"evil?FAILED NOT_IN_OBOM image \"x\"","obomDigests":[],"document":1,"objectKind":"Pod","objectNamespace":"","objectName":"` + n + `","path":"spec.containers[0]","container":"c1"}`
	f2 := `{"reason":"BAD_REFERENCE","image":"` + bs + `u003cscript` + bs + `u003e` + bs + `u0026???","obomDigests":[],"document":1,"objectKind":"Pod","objectNamespace":"","objectName":"` + n + `","path":"spec.containers[1]","container":"c2"}`
	f3 := `{"reason":"BAD_REFERENCE","image":"` + a + `","obomDigests":[],"document":1,"objectKind":"Pod","objectNamespace":"","objectName":"` + n + `","path":"spec.containers[2]","container":"c3"}`
	r := ciStdin(input, cmd.CheckImagesFormatJSON)
	ciWant(t, "JSON", r, 3, `{"formatVersion":1,"kind":"IMAGE_CHECK","result":"FAILED","listSource":"TAG_SOURCE_FILE",`+ciInputKeys([]byte(input))+
		`,"documents":1,"images":3,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":3,"failuresListed":3,"failures":[`+f1+`,`+f2+`,`+f3+`]}`+"\n", "")
	if strings.ContainsAny(r.stdout, "<>&") {
		t.Fatalf("the JSON output holds < > or &")
	}
	d := ciDecode(t, r.stdout)
	if d.Failures[0].Image != `evil?FAILED NOT_IN_OBOM image "x"` || len(d.Failures[0].Image) != 33 ||
		d.Failures[1].Image != "<script>&???" || d.Failures[2].Image != a || len(a) != 259 || d.Failures[0].ObjectName != n || len(n) != 103 {
		t.Fatalf("decoded: %+v", d.Failures)
	}

	text := ciStdin(input, cmd.CheckImagesFormatText)
	ciWant(t, "text", text, 3, ciL("FAILED", 3, 3, 1, 0)+"\n"+
		`FAILED BAD_REFERENCE image "evil?FAILED NOT_IN_OBOM image \"x\"" at Pod "`+n+`" namespace "" container "c1" (document 1, spec.containers[0])`+"\n"+
		`FAILED BAD_REFERENCE image "<script>&???" at Pod "`+n+`" namespace "" container "c2" (document 1, spec.containers[1])`+"\n"+
		`FAILED BAD_REFERENCE image "`+a+`" at Pod "`+n+`" namespace "" container "c3" (document 1, spec.containers[2])`+"\n", "")
	for _, out := range []string{r.stdout, text.stdout} {
		for i := 0; i < len(out); i++ {
			if c := out[i]; c != '\n' && (c < 0x20 || c > 0x7e) {
				t.Fatalf("byte %d is 0x%02x", i, c)
			}
		}
	}
}

// T-4717: the list bound keeps the whole count.
func TestCheckImagesAtMostOneHundredFailuresListed(t *testing.T) {
	var b strings.Builder
	b.WriteString("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: many\nspec:\n  template:\n    spec:\n      containers:\n")
	for i := 0; i < 150; i++ {
		fmt.Fprintf(&b, "      - name: c%d\n        image: unlisted/i%d:1\n", i, i)
	}
	r := ciStdin(b.String(), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Failed != 150 || d.FailuresListed != 100 || len(d.Failures) != 100 {
		t.Fatalf("got %d, failed %d, listed %d, %d elements", r.code, d.Failed, d.FailuresListed, len(d.Failures))
	}
	text := ciStdin(b.String(), cmd.CheckImagesFormatText)
	if !strings.HasSuffix(text.stdout, "\n... and 50 more failures not listed\n") {
		t.Fatalf("text form ends %q", text.stdout[len(text.stdout)-60:])
	}
}

// T-4718: only image references and object names leave the input; the command writes nothing.
func TestCheckImagesPrintsNoManifestContentAndWritesNoFile(t *testing.T) {
	input := string(ciRead(t, "fail.yaml")) + "---\napiVersion: v1\nkind: Secret\nmetadata:\n  name: s\nstringData:\n  password: MARKER-382\n  MARKER-382: x\n" +
		"---\napiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n  - name: c\n    image: unlisted/x:1\n    env:\n    - name: E\n      value: MARKER-382\n"
	dir := t.TempDir()
	file := filepath.Join(dir, "rendered.yaml")
	if err := os.WriteFile(file, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []cmd.CheckImagesFormat{cmd.CheckImagesFormatJSON, cmd.CheckImagesFormatText} {
		r := ciRunWith(ciOpts(file, format), nil)
		if r.code != 3 || strings.Contains(r.stdout+r.stderr, "MARKER-382") {
			t.Fatalf("%s: exit %d, a marker leaked: %v", format, r.code, strings.Contains(r.stdout+r.stderr, "MARKER-382"))
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the directory holds %v %v", entries, err)
	}
	if b, _ := os.ReadFile(file); string(b) != input {
		t.Fatalf("the input changed")
	}
}

// ciChildArgs is the environment variable that makes a test binary run the command.
const ciChildArgs = "REARM_TEST_CHECKIMAGES_ARGS"

// ciMaybeChild: in the child, run the real command with the arguments of the environment and end.
func ciMaybeChild() {
	args := os.Getenv(ciChildArgs)
	if args == "" {
		return
	}
	var argv []string
	if err := json.Unmarshal([]byte(args), &argv); err != nil {
		os.Exit(99)
	}
	os.Args = append([]string{"rearm"}, argv...)
	cmd.Execute()
	os.Exit(0)
}

// ciChild runs the test named run as a child with an empty home and no REARM_ variables except the
// ones given; it returns the exit code and both streams.
func ciChild(t *testing.T, run string, args []string, stdin []byte, env ...string) ciRun {
	t.Helper()
	var childEnv []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "REARM_") && !strings.HasPrefix(kv, "HOME=") {
			childEnv = append(childEnv, kv)
		}
	}
	argv, _ := json.Marshal(args)
	childEnv = append(childEnv, "HOME="+t.TempDir(), ciChildArgs+"="+string(argv))
	child := exec.Command(os.Args[0], "-test.run=^"+run+"$")
	child.Env = append(childEnv, env...)
	child.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	code := 0
	if err := child.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	return ciRun{code, stdout.String(), stderr.String()}
}

// T-4719: the flags are wired to the options and the exit code leaves the process.
func TestCheckImagesThroughTheRealCommand(t *testing.T) {
	ciMaybeChild()
	run := "TestCheckImagesThroughTheRealCommand"
	r := ciChild(t, run, []string{"devops", "checkimages", "--rendered", ciPath("one-unknown.yaml"), "--tagsource", ciPath("obom.cdx.json"), "--format", "json"}, nil)
	ciWant(t, "one-unknown.yaml", r, 3, ciOneUnknownDocument(ciRead(t, "one-unknown.yaml"), "TAG_SOURCE_FILE"), "")
	r = ciChild(t, run, []string{"devops", "checkimages", "--rendered", ciPath("pass.yaml"), "--tagsource", ciPath("obom.cdx.json"), "--format", "json"}, nil)
	ciWant(t, "pass.yaml", r, 0, ciPassDocument(ciRead(t, "pass.yaml")), "")
}

// T-4720: the document is read as the ordinary mode of sigs.k8s.io/yaml reads it: aliases
// resolved, the last of two equal keys.
func TestCheckImagesReadsAsTheYamlLibraryDoes(t *testing.T) {
	alias := "img: &img unlisted/aliased:1\napiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: a\nspec:\n  template:\n    spec:\n      containers:\n      - name: c\n        image: *img\n"
	r := ciStdin(alias, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || len(d.Failures) != 1 || d.Failures[0].Reason != "NOT_IN_OBOM" || d.Failures[0].Image != "unlisted/aliased:1" {
		t.Fatalf("alias: %d %+v", r.code, d)
	}
	twice := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n  - name: c\n    image: registry.example.com/team/api@" + ciD("a") + "\n    image: unlisted/second:1\n"
	r = ciStdin(twice, cmd.CheckImagesFormatJSON)
	d = ciDecode(t, r.stdout)
	if r.code != 3 || d.Failed != 1 || d.Failures[0].Image != "unlisted/second:1" {
		t.Fatalf("a key twice: %d %+v", r.code, d)
	}
}

// T-4722: a pattern text in an object that is not a built-in workload is counted and not judged
// (D20); an anchored list name is not read; an anchored key is not the key image.
func TestCheckImagesPolicyPatternsAreCounted(t *testing.T) {
	input := ciRead(t, "policy.yaml")
	ciWant(t, "JSON", ciRunWith(ciOpts(ciPath("policy.yaml"), cmd.CheckImagesFormatJSON), nil), 0,
		`{"formatVersion":1,"kind":"IMAGE_CHECK","result":"PASSED","listSource":"TAG_SOURCE_FILE",`+ciInputKeys(input)+`,"documents":2,"images":1,"containersWithoutImage":1,"patternsNotChecked":2,"obomEntries":7,"obomEntriesUnusable":1,"failed":0,"failuresListed":0,"failures":[]}`+"\n", "")
	ciWant(t, "text", ciRunWith(ciOpts(ciPath("policy.yaml"), cmd.CheckImagesFormatText), nil), 0,
		"Image check PASSED: images 1, failed 0, documents 2, containers without image 1, patterns not checked 2, OBOM entries 7 (unusable 1), list source TAG_SOURCE_FILE\n", "")
}

// T-4723: in each of the nine built-in workloads a pattern text stays BAD_REFERENCE; the object is
// the nearest one; the version is not compared; the API group is.
func TestCheckImagesPatternInBuiltInWorkloadFails(t *testing.T) {
	r := ciRunWith(ciOpts(ciPath("pattern-in-workload.yaml"), cmd.CheckImagesFormatJSON), nil)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Documents != 13 || d.Images != 12 || d.PatternsNotChecked != 1 || d.Failed != 12 || d.FailuresListed != 12 {
		t.Fatalf("counts: %d %+v", r.code, d)
	}
	tpl := "spec.template.spec.containers[0]"
	pattern := "!*:latest"
	want := []struct {
		document                int
		kind, name, path, image string
	}{
		{1, "Pod", "pod", "spec.containers[0]", pattern},
		{2, "PodTemplate", "podtemplate", "template.spec.containers[0]", pattern},
		{3, "ReplicationController", "replicationcontroller", tpl, pattern},
		{4, "Deployment", "deployment", tpl, pattern},
		{5, "StatefulSet", "statefulset", tpl, pattern},
		{6, "DaemonSet", "daemonset", tpl, pattern},
		{7, "ReplicaSet", "replicaset", tpl, pattern},
		{8, "Job", "job", tpl, pattern},
		{9, "CronJob", "cronjob", "spec.jobTemplate.spec.template.spec.containers[0]", pattern},
		{10, "Pod", "in-list", "items[0].spec.containers[0]", "registry.example.com/*"},
		{11, "Deployment", "made", "spec.rules[0].generate.data.spec.template.spec.containers[0]", pattern},
		{12, "Deployment", "old", tpl, pattern},
	}
	for i, w := range want {
		f := d.Failures[i]
		if f.Reason != "BAD_REFERENCE" || len(f.ObomDigests) != 0 || f.Document != w.document || f.ObjectKind != w.kind || f.ObjectName != w.name || f.Path != w.path || f.Image != w.image {
			t.Fatalf("failure %d: want %+v, got %+v", i, w, f)
		}
	}
}

// T-4724: the generic reach is kept; each of the seven characters alone makes a pattern text, in a
// volume too; each of { } $ alone keeps BAD_REFERENCE; a field that is not a string is case 4.
func TestCheckImagesPatternTextRule(t *testing.T) {
	images := []string{"unlisted/widget:1", "registry.example.com/team/*", "!nginx", "a?c", "a | b", "a&b", "a<b", "a>b",
		"{{ .Values.image }}", "a*{", "a*}", "a*$", "nginx "}
	var b strings.Builder
	b.WriteString("apiVersion: example.com/v1\nkind: Widget\nmetadata:\n  name: w\n  namespace: shop\nspec:\n  template:\n    spec:\n      containers:\n")
	for i, image := range images {
		fmt.Fprintf(&b, "      - name: c%d\n        image: %q\n", i, image)
	}
	b.WriteString("      - name: c13\n        image:\n          repository: x/y\n          tag: \"1\"\n")
	b.WriteString("      volumes:\n      - name: v\n        image:\n          reference: \"registry.example.com/*\"\n")
	r := ciStdin(b.String(), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Documents != 1 || d.Images != 7 || d.ContainersWithoutImage != 0 || d.PatternsNotChecked != 8 || d.Failed != 7 || d.FailuresListed != 7 {
		t.Fatalf("counts: %d %+v", r.code, d)
	}
	want := []struct {
		reason, image string
		index         int
	}{
		{"NOT_IN_OBOM", "unlisted/widget:1", 0},
		{"BAD_REFERENCE", "{{ .Values.image }}", 8},
		{"BAD_REFERENCE", "a*{", 9},
		{"BAD_REFERENCE", "a*}", 10},
		{"BAD_REFERENCE", "a*$", 11},
		{"BAD_REFERENCE", "nginx ", 12},
		{"BAD_REFERENCE", "", 13},
	}
	for i, w := range want {
		f := d.Failures[i]
		if f.Reason != w.reason || f.Image != w.image || f.Path != fmt.Sprintf("spec.template.spec.containers[%d]", w.index) || f.Container != fmt.Sprintf("c%d", w.index) ||
			f.ObjectKind != "Widget" || f.ObjectName != "w" || f.ObjectNamespace != "shop" || len(f.ObomDigests) != 0 {
			t.Fatalf("failure %d: want %+v, got %+v", i, w, f)
		}
	}
	text := ciStdin(b.String(), cmd.CheckImagesFormatText)
	lines := strings.Split(strings.TrimSuffix(text.stdout, "\n"), "\n")
	if len(lines) != 8 || lines[0] != "Image check FAILED: images 7, failed 7, documents 1, containers without image 0, patterns not checked 8, OBOM entries 7 (unusable 1), list source TAG_SOURCE_FILE" {
		t.Fatalf("text form %q", text.stdout)
	}
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l, "FAILED ") {
			t.Fatalf("text line %q", l)
		}
	}
}

// T-4725: a plain reference in a policy is judged like any image, and passes only as a listed name
// with a listed digest; an image a policy adds is judged.
func TestCheckImagesPlainReferenceInPolicyIsJudged(t *testing.T) {
	rule := func(image string) string {
		return "  - name: r\n    validate:\n      pattern:\n        spec:\n          containers:\n          - image: \"" + image + "\"\n"
	}
	input := "apiVersion: kyverno.io/v1\nkind: ClusterPolicy\nmetadata:\n  name: exact\nspec:\n  rules:\n" +
		rule("nginx") + rule("redis:6.2.4") + rule("redis@"+ciD("c")) +
		"  - name: add\n    mutate:\n      patchStrategicMerge:\n        spec:\n          containers:\n          - name: sidecar\n            image: unlisted/sidecar:1\n"
	r := ciStdin(input, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 3 || d.Images != 4 || d.PatternsNotChecked != 0 || d.Failed != 3 {
		t.Fatalf("counts: %d %+v", r.code, d)
	}
	want := []ciFailure{
		{"NOT_IN_OBOM", "nginx", []string{}, 1, "ClusterPolicy", "", "exact", "spec.rules[0].validate.pattern.spec.containers[0]", ""},
		{"NO_DIGEST_IN_REFERENCE", "redis:6.2.4", []string{ciD("c")}, 1, "ClusterPolicy", "", "exact", "spec.rules[1].validate.pattern.spec.containers[0]", ""},
		{"NOT_IN_OBOM", "unlisted/sidecar:1", []string{}, 1, "ClusterPolicy", "", "exact", "spec.rules[3].mutate.patchStrategicMerge.spec.containers[0]", "sidecar"},
	}
	if !reflect.DeepEqual(d.Failures, want) {
		t.Fatalf("want %+v\ngot  %+v", want, d.Failures)
	}
}

// T-4726: a digest followed by :tag parses and is an unsupported digest, not a bad reference.
func TestCheckImagesDigestFollowedByTag(t *testing.T) {
	image := "docker.io/taleodor/mafia-express:21.08.3@" + ciD("b") + ":latest"
	input := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n  - name: c\n    image: " + image + "\n"
	ciWant(t, "digest and tag", ciStdin(input, cmd.CheckImagesFormatText), 3, ciL("FAILED", 1, 1, 1, 0)+"\n"+
		`FAILED UNSUPPORTED_DIGEST image "`+image+`" at Pod "p" namespace "" container "c" (document 1, spec.containers[0]); OBOM digests: `+ciD("b")+"\n", "")
}

const ciNoDocument = "Error: the rendered manifests hold no document\n"

// T-4727: nothing to check is neither a pass nor a refusal; it is decided before the list is read.
func TestCheckImagesNoDocumentCouldNotRun(t *testing.T) {
	commentsOnly := "  \n---\n# only a comment\n--- # x\n\n---\n"
	for _, input := range []string{"", commentsOnly, "\n"} {
		for _, format := range []cmd.CheckImagesFormat{cmd.CheckImagesFormatJSON, cmd.CheckImagesFormatText} {
			ciWant(t, fmt.Sprintf("%q", input), ciStdin(input, format), 1, "", ciNoDocument)
		}
	}
	result := filepath.Join(t.TempDir(), "result.json")
	opts := ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.Stdout, opts.ResultFile = cmd.CheckImagesStdoutManifests, result
	ciWant(t, "passthrough", ciRunWith(opts, []byte(commentsOnly)), 1, "", ciNoDocument)
	if _, err := os.Stat(result); !os.IsNotExist(err) {
		t.Fatalf("a result file exists: %v", err)
	}
	opts = ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.TagSourceFile = filepath.Join(t.TempDir(), "missing.json")
	ciWant(t, "before the list", ciRunWith(opts, nil), 1, "", ciNoDocument)
}

// T-4728: a root that is a scalar or a list is a counted, unreadable document; an explicit null is
// not counted; the comment-only document gets no number.
func TestCheckImagesWhatIsCounted(t *testing.T) {
	for _, input := range []string{"hello\n", "42\n", "- a\n", "# a comment\n---\nhello\n"} {
		ciWant(t, input, ciStdin(input, cmd.CheckImagesFormatText), 3, ciL("FAILED", 0, 1, 1, 0)+"\nFAILED UNREADABLE_DOCUMENT document 1\n", "")
	}
	for _, input := range []string{"null\n", "~\n"} {
		ciWant(t, input, ciStdin(input, cmd.CheckImagesFormatText), 1, "", ciNoDocument)
	}
}

// The passthrough input P of design 4.1, built from Go text so that no editor or git setting can
// change a line end.
const (
	ciPassthroughHead = "# rendered by a test\n---\napiVersion:   v1\nkind: ConfigMap\nmetadata:\n  name:    cm   # odd spacing\ndata:\n  k: v\n" +
		"--- # second\r\napiVersion: v1\r\nkind: Pod\r\nmetadata:\r\n  name: p\r\nspec:\r\n  containers:\r\n  - name: c\r\n    image: redis@sha256:"
	ciPassthroughTail = "\r\n---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: last}"
	ciShaP            = "06b2dc79e1e15f3ed2ca628c207009b08910b4aa79cab289af9fe0c50237cd44"
	ciShaPf           = "51d760f9e3b1571b80750d56891e019336d62ab86a5834318ced8a11fd0d7b4f"
	ciRP              = `{"formatVersion":1,"kind":"IMAGE_CHECK","result":"PASSED","listSource":"TAG_SOURCE_FILE","inputBytes":356,"inputSha256":"06b2dc79e1e15f3ed2ca628c207009b08910b4aa79cab289af9fe0c50237cd44","documents":3,"images":1,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":0,"failuresListed":0,"failures":[]}` + "\n"
)

var (
	ciP  = ciPassthroughHead + strings.Repeat("c", 64) + ciPassthroughTail
	ciPf = ciPassthroughHead + strings.Repeat("0", 64) + ciPassthroughTail
	// ciRF is the result of Pf (T-4730 a)
	ciRF = `{"formatVersion":1,"kind":"IMAGE_CHECK","result":"FAILED","listSource":"TAG_SOURCE_FILE","inputBytes":356,"inputSha256":"51d760f9e3b1571b80750d56891e019336d62ab86a5834318ced8a11fd0d7b4f","documents":3,"images":1,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":1,"failuresListed":1,"failures":[{"reason":"DIGEST_MISMATCH","image":"redis@` + ciD("0") + `","obomDigests":["` + ciD("c") + `"],"document":2,"objectKind":"Pod","objectNamespace":"","objectName":"p","path":"spec.containers[0]","container":"c"}]}` + "\n"
)

// ciPassthrough: the options of the passthrough form with the main list.
func ciPassthrough(rendered, resultFile string) cmd.CheckImagesOptions {
	opts := ciOpts(rendered, cmd.CheckImagesFormatJSON)
	opts.Stdout, opts.ResultFile = cmd.CheckImagesStdoutManifests, resultFile
	return opts
}

func ciFileHolds(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != want {
		t.Fatalf("%s: want %q, got %q %v", path, want, b, err)
	}
}

func ciNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s exists: %v", path, err)
	}
}

func ciDirHolds(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !reflect.DeepEqual(got, names) {
		t.Fatalf("%s holds %v, want %v", dir, got, names)
	}
}

// T-4729: after a pass the bytes read leave unchanged; the result is in the file and not on stdout;
// the digest is that of the bytes read (D23, D24).
func TestCheckImagesPassthroughPass(t *testing.T) {
	sum := sha256.Sum256([]byte(ciP))
	if len(ciP) != 356 || hex.EncodeToString(sum[:]) != ciShaP {
		t.Fatalf("the bytes of P differ from the design's: %d bytes", len(ciP))
	}
	dir := t.TempDir()
	result := filepath.Join(dir, "result.json")
	ciWant(t, "stdin", ciRunWith(ciPassthrough("-", result), []byte(ciP)), 0, ciP, "")
	ciFileHolds(t, result, ciRP)
	if info, err := os.Stat(result); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("result file mode: %v %v", info, err)
	}
	ciDirHolds(t, dir, "result.json")

	dir = t.TempDir()
	input := filepath.Join(dir, "p.yaml")
	if err := os.WriteFile(input, []byte(ciP), 0o600); err != nil {
		t.Fatal(err)
	}
	result = filepath.Join(dir, "result2.json")
	ciWant(t, "file", ciRunWith(ciPassthrough(input, result), nil), 0, ciP, "")
	ciFileHolds(t, result, ciRP)
	ciDirHolds(t, dir, "p.yaml", "result2.json")
}

// T-4730: a refusal and could not run pass nothing on; the refusal is in the file; the line on
// stderr carries a number and no text of the input.
func TestCheckImagesPassthroughNoPass(t *testing.T) {
	sum := sha256.Sum256([]byte(ciPf))
	if len(ciPf) != 356 || hex.EncodeToString(sum[:]) != ciShaPf {
		t.Fatalf("the bytes of Pf differ from the design's")
	}
	result := filepath.Join(t.TempDir(), "result.json")
	ciWant(t, "refused", ciRunWith(ciPassthrough("-", result), []byte(ciPf)), 3, "", "Error: the image check failed (failed: 1); no manifest was passed on\n")
	ciFileHolds(t, result, ciRF)

	result = filepath.Join(t.TempDir(), "result.json")
	opts := ciPassthrough("-", result)
	opts.TagSourceFile = filepath.Join(t.TempDir(), "list.json")
	if err := os.WriteFile(opts.TagSourceFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	ciWant(t, "no list", ciRunWith(opts, []byte(ciP)), 1, "", "Error: the image list is not a CycloneDX document with a components array\n")
	ciNoFile(t, result)

	opts = ciPassthrough("-", result)
	opts.Format = "JSON"
	ciWant(t, "usage", ciRunWith(opts, []byte(ciP)), 2, "", "Error: --format must be text or json\n")
	ciNoFile(t, result)

	ciWant(t, "too large", ciRunWith(ciPassthrough("-", result), bytes.Repeat([]byte("#"), 67108865)), 1, "", "Error: the rendered manifests are larger than 67108864 bytes\n")
	ciNoFile(t, result)
}

// T-4731: the file is created new and never overwritten, so a file found after a run is that
// run's; no manifest leaves when the result cannot be written; the two usage errors.
func TestCheckImagesPassthroughResultFile(t *testing.T) {
	existing := filepath.Join(t.TempDir(), "result.json")
	if err := os.WriteFile(existing, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, filepath.Join(t.TempDir(), "missing", "result.json")} {
		r := ciRunWith(ciPassthrough("-", path), []byte(ciP))
		if r.code != 1 || r.stdout != "" || !strings.HasPrefix(r.stderr, "Error: cannot write the result file: ") {
			t.Fatalf("%s: got %d %q %q", path, r.code, r.stdout, r.stderr)
		}
	}
	ciFileHolds(t, existing, "old")

	ciWant(t, "no resultfile", ciRunWith(ciPassthrough("-", ""), []byte(ciP)), 2, "",
		"Error: --passthrough needs --resultfile: standard output carries the manifests, so the result needs a file\n")
	result := filepath.Join(t.TempDir(), "result.json")
	opts := ciOpts("-", cmd.CheckImagesFormatJSON)
	opts.ResultFile = result
	ciWant(t, "no passthrough", ciRunWith(opts, []byte(ciP)), 2, "", "Error: --resultfile is used with --passthrough only\n")
	ciNoFile(t, result)
}

// T-4732: the digest is that of all bytes read, the same for a file and for standard input, and one
// byte more changes it; an empty mapping is a counted document; the text form carries no digest.
func TestCheckImagesInputDigestInThePlainForm(t *testing.T) {
	doc := func(n int, sha string) string {
		return fmt.Sprintf(`{"formatVersion":1,"kind":"IMAGE_CHECK","result":"PASSED","listSource":"TAG_SOURCE_FILE","inputBytes":%d,"inputSha256":"%s","documents":1,"images":0,"containersWithoutImage":0,"patternsNotChecked":0,"obomEntries":7,"obomEntriesUnusable":1,"failed":0,"failuresListed":0,"failures":[]}`+"\n", n, sha)
	}
	three := doc(3, "ca3d163bab055381827226140568f3bef7eaac187cebd76878e0b63e9e442356")
	ciWant(t, "stdin", ciStdin("{}\n", cmd.CheckImagesFormatJSON), 0, three, "")
	file := filepath.Join(t.TempDir(), "r.yaml")
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ciWant(t, "file", ciRunWith(ciOpts(file, cmd.CheckImagesFormatJSON), nil), 0, three, "")
	ciWant(t, "four bytes", ciStdin("{}\n\n", cmd.CheckImagesFormatJSON), 0, doc(4, "c5c24f7ca1c946fa4dfd44407409c8e11ec6e41f0e1c7c45bf8381b42afb31f1"), "")
	ciWant(t, "text", ciStdin("{}\n", cmd.CheckImagesFormatText), 0, ciL("PASSED", 0, 0, 1, 0)+"\n", "")
}

// T-4733: the two flags are wired to the options; they can also come from the environment; the
// exit code leaves the process.
func TestCheckImagesPassthroughThroughTheRealCommand(t *testing.T) {
	ciMaybeChild()
	run := "TestCheckImagesPassthroughThroughTheRealCommand"
	base := []string{"devops", "checkimages", "--rendered", "-", "--tagsource", ciPath("obom.cdx.json"), "--format", "json"}
	dir := t.TempDir()

	a := filepath.Join(dir, "a.json")
	ciWant(t, "flags", ciChild(t, run, append(append([]string{}, base...), "--passthrough", "--resultfile", a), []byte(ciP)), 0, ciP, "")
	ciFileHolds(t, a, ciRP)

	b := filepath.Join(dir, "b.json")
	ciWant(t, "environment", ciChild(t, run, base, []byte(ciP), "REARM_PASSTHROUGH=true", "REARM_RESULTFILE="+b), 0, ciP, "")
	ciFileHolds(t, b, ciRP)

	c := filepath.Join(dir, "c.json")
	r := ciChild(t, run, append(append([]string{}, base...), "--passthrough", "--resultfile", c), []byte(ciPf))
	if r.code != 3 || r.stdout != "" {
		t.Fatalf("refused: %d %q %q", r.code, r.stdout, r.stderr)
	}
	ciFileHolds(t, c, ciRF)

	ciWant(t, "passthrough alone", ciChild(t, run, base, []byte(ciP), "REARM_PASSTHROUGH=true"), 2, "",
		"Error: --passthrough needs --resultfile: standard output carries the manifests, so the result needs a file\n")
}

// ciFailingStdout reads the result file on its first write (it must be complete by then), takes a
// few bytes and fails.
type ciFailingStdout struct {
	t          *testing.T
	resultFile string
	sawResult  string
}

func (w *ciFailingStdout) Write(p []byte) (int, error) {
	b, _ := os.ReadFile(w.resultFile)
	w.sawResult = string(b)
	return 10, errors.New("broken pipe")
}

// T-4734 (the reviews' note): the result file is complete before the first byte of the manifests
// leaves; a failed write of the manifests is exit 1 with its line, and the file says PASSED.
func TestCheckImagesPassthroughManifestWriteFails(t *testing.T) {
	result := filepath.Join(t.TempDir(), "result.json")
	stdout := &ciFailingStdout{t: t, resultFile: result}
	var stderr bytes.Buffer
	code := cmd.RunCheckImages(ciPassthrough("-", result), strings.NewReader(ciP), stdout, &stderr)
	if code != 1 || stderr.String() != "Error: cannot write the manifests: broken pipe\n" || stdout.sawResult != ciRP {
		t.Fatalf("got %d %q, the file at the first write: %q", code, stderr.String(), stdout.sawResult)
	}
	ciFileHolds(t, result, ciRP)
}
