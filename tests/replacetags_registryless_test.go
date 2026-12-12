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
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
	"sigs.k8s.io/yaml"
)

// devops replacetags and the image block with repository: and tag: and no registry: (the layout
// helm create writes). For an image the list knows, the repository: line is kept and the tag: line
// gets "tag@digest"; with a digest: or sha: line the tag and the digest go to their own lines. A block
// the form does not claim is written as before, byte for byte.

const registrylessDir = "replacetags_registryless"

// registrylessListL1 is the list L1 of the tests (cyclonedx), registrylessListL2 the list L2 (text)
const (
	registrylessListL1 = "mafia_tag_source_cdx.json"
	registrylessListL2 = registrylessDir + "/list.txt"
)

// the digests of the list L1: mafia-express (E), mafia-vue (V) and redis (C)
const (
	registrylessE = "sha256:7205756e730e3c614f30509bdb33770f5816897abb49aa8308364fec1864882d"
	registrylessV = "sha256:daa1335d480d9786f9dc1383727ea67b8c141f07ac464cc65afd11db7cff7153"
	registrylessC = "sha256:7e2c6181ad5c425443b56c7c73a9cd6df24a122345847d1ea9bb86a5afc76325"
)

// registrylessD is sha256: followed by the character x 64 times, the digests of the list L2
func registrylessD(x string) string {
	return "sha256:" + strings.Repeat(x, 64)
}

const registrylessChildArgsEnv = "REARM_TEST_REPLACETAGS_REGISTRYLESS_ARGS"

// registrylessPath is the path of a fixture or an expected file of these tests
func registrylessPath(name string) string {
	return filepath.Join(registrylessDir, name)
}

func registrylessRead(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(registrylessPath(name))
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return string(b)
}

// registrylessReplace runs devops replacetags in process (rig G) and returns the replaced text
func registrylessReplace(list string, typeVal string, infile string) string {
	var replaceTagsVars cmd.ReplaceTagsVars
	replaceTagsVars.TagSourceFile = list
	replaceTagsVars.TypeVal = typeVal
	replaceTagsVars.Infile = infile
	return cmd.ReplaceTags(replaceTagsVars)
}

// registrylessL1 and registrylessL2 run rig G on a fixture of these tests with the list L1 or L2
func registrylessL1(name string) string {
	return registrylessReplace(registrylessListL1, "cyclonedx", registrylessPath(name))
}

func registrylessL2(name string) string {
	return registrylessReplace(registrylessListL2, "text", registrylessPath(name))
}

// registrylessGolden runs rig G and compares the text with the expected file
func registrylessGolden(t *testing.T, got string, expected string) {
	t.Helper()
	if want := registrylessRead(t, expected); got != want {
		t.Fatalf("replaced text differs from %s\nwant:\n%s\ngot:\n%s", expected, want, got)
	}
}

// runRegistrylessChild runs devops replacetags through the real command in a child process (rig X)
// with the given arguments, and returns its exit code and both streams. The child gets an empty HOME
// and none of the caller's REARM_ variables.
func runRegistrylessChild(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	argv, err := json.Marshal(append([]string{"devops", "replacetags"}, args...))
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "REARM_") && !strings.HasPrefix(kv, "HOME=") {
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+t.TempDir(), registrylessChildArgsEnv+"="+string(argv))
	child := exec.Command(os.Args[0], "-test.run=^TestReplaceTagsRegistrylessChild$")
	child.Env = env
	var stdout, stderr strings.Builder
	child.Stdout, child.Stderr = &stdout, &stderr
	runErr := child.Run()
	code := 0
	if runErr != nil {
		ee, ok := runErr.(*exec.ExitError)
		if !ok {
			t.Fatalf("%v: the child did not run: %v", args, runErr)
		}
		code = ee.ExitCode()
	}
	return code, stdout.String(), stderr.String()
}

// TestReplaceTagsRegistrylessChild is the child of runRegistrylessChild; without its variable it does nothing.
func TestReplaceTagsRegistrylessChild(t *testing.T) {
	args := os.Getenv(registrylessChildArgsEnv)
	if args == "" {
		return
	}
	var argv []string
	if err := json.Unmarshal([]byte(args), &argv); err != nil {
		os.Exit(4)
	}
	os.Args = append([]string{os.Args[0]}, argv...)
	cmd.Execute()
	os.Exit(0)
}

// registrylessChildMustPass runs rig X and checks exit 0 and stdout
func registrylessChildMustPass(t *testing.T, want string, args ...string) {
	t.Helper()
	code, stdout, stderr := runRegistrylessChild(t, args...)
	if code != 0 {
		t.Fatalf("%v: want exit 0, got %d\nstdout: %s\nstderr: %s", args, code, stdout, stderr)
	}
	if stdout != want {
		t.Fatalf("%v: stdout differs\nwant:\n%q\ngot:\n%q", args, want, stdout)
	}
}

// T-4900: the helm create block: repository kept, tag gets "tag@digest", comments and other keys
// kept, an empty chart tag is claimed; the form run over its own output writes the same text.
func TestReplaceTagsRegistrylessHelmCreate(t *testing.T) {
	got := registrylessL1("helm_create.yaml")
	registrylessGolden(t, got, "expected_helm_create.yaml")

	again := filepath.Join(t.TempDir(), "again.yaml")
	if err := os.WriteFile(again, []byte(got), 0o600); err != nil {
		t.Fatal(err)
	}
	if second := registrylessReplace(registrylessListL1, "cyclonedx", again); second != got {
		t.Fatalf("fed its own output, the text changed\nfirst:\n%s\nsecond:\n%s", got, second)
	}
}

// T-4901: the value reader (plain, both quote kinds, the empty forms, a comment) and one name in
// several spellings; every value written is in double quotes.
func TestReplaceTagsRegistrylessSpellings(t *testing.T) {
	registrylessGolden(t, registrylessL1("spellings.yaml"), "expected_spellings.yaml")
}

// T-4902: a registry host; the chart's tag when the entry has none; two entries with one answer; an
// earlier pin replaced.
func TestReplaceTagsRegistrylessListCases(t *testing.T) {
	registrylessGolden(t, registrylessL2("list_cases.yaml"), "expected_list_cases.yaml")
}

// T-4903: a block with a digest: or sha: line; a tag that looks like a number stays a text.
func TestReplaceTagsRegistrylessDigestLines(t *testing.T) {
	got := registrylessL2("digest_lines.yaml")
	registrylessGolden(t, got, "expected_digest_lines.yaml")

	var values map[string]interface{}
	if err := yaml.Unmarshal([]byte(got), &values); err != nil {
		t.Fatalf("the output is not YAML: %v", err)
	}
	if tag, ok := registrylessValue(values, "one", "tag").(string); !ok || tag != "1.10" {
		t.Fatalf("one.image.tag must be the text 1.10, got %#v", registrylessValue(values, "one", "tag"))
	}
}

// T-4904: no line of a claimed block is dropped or moved; its other lines take the line path (a
// placeholder with a default, another image value); a list at the key's indentation is in the block.
func TestReplaceTagsRegistrylessOtherLines(t *testing.T) {
	registrylessGolden(t, registrylessL1("other_lines.yaml"), "expected_other_lines.yaml")
}

// T-4905: a one-line image, the four-key and three-key blocks and a block that is no image are
// written as before beside a claimed block.
func TestReplaceTagsRegistrylessMixed(t *testing.T) {
	registrylessGolden(t, registrylessL1("mixed.yaml"), "expected_mixed.yaml")
}

// T-4906: the existing forms, byte for byte: the seven golden cases of replacetags_test.go.
func TestReplaceTagsRegistrylessExistingGoldens(t *testing.T) {
	for _, c := range []struct{ list, typeVal, infile, expected string }{
		{"mafia_tag_source_cdx.json", "cyclonedx", "values_mafia.yaml", "expected_values_mafia.yaml"},
		{"traefik_tag_source_cdx.json", "cyclonedx", "traefik_values.yaml", "expected_values_traefik.yaml"},
		{"mafia_tag_source_cdx.json", "cyclonedx", "values_mafia_bitnami_style.yaml", "expected_values_mafia_bitnami_style.yaml"},
		{"mafia_tag_source_cdx.json", "cyclonedx", "values_mafia_bitnami_merged_style.yaml", "expected_values_mafia_bitnami_merged_style.yaml"},
		{"alertmanager_tag_source_cdx.json", "cyclonedx", "values_bitnami_sha_field.yaml", "expected_values_bitnami_sha_field.yaml"},
		{"tag_as_digest_source.txt", "text", "values_tag_as_digest.yaml", "expected_values_tag_as_digest.yaml"},
		{"tag_as_digest_no_tag_source.txt", "text", "values_tag_as_digest.yaml", "expected_values_tag_as_digest_no_tag.yaml"},
	} {
		t.Run(c.infile+" "+c.list, func(t *testing.T) {
			want, err := os.ReadFile(c.expected)
			if err != nil {
				t.Fatalf("reading %s: %v", c.expected, err)
			}
			if got := registrylessReplace(c.list, c.typeVal, c.infile); got != string(want) {
				t.Fatalf("replaced text differs from %s\nwant:\n%s\ngot:\n%s", c.expected, want, got)
			}
		})
	}
}

// T-4907: every shape the form does not claim is written as before: an unknown image, another
// registry, repository only, a tag in the repository value, no usable digest, two answers, a
// template, a placeholder, no tag at all, a cut block, a key other than image:, a header with a
// comment, and a list text that is not a tag.
func TestReplaceTagsRegistrylessAsToday(t *testing.T) {
	registrylessGolden(t, registrylessL2("as_today.yaml"), "expected_as_today.yaml")
}

// T-4908: the for-diff output and the install output carry the same block.
func TestReplaceTagsRegistrylessForDiff(t *testing.T) {
	want := registrylessRead(t, "expected_helm_create.yaml")
	infile := registrylessPath("helm_create.yaml")
	registrylessChildMustPass(t, want, "--tagsource", registrylessListL1, "--infile", infile, "--fordiff=true")
	registrylessChildMustPass(t, want, "--tagsource", registrylessListL1, "--infile", infile, "--provenance=false")
}

// T-4909: the form applies in every parse mode; a claimed block passes strict parse with the form's
// bytes, and an unknown image still fails strict parse.
func TestReplaceTagsRegistrylessParseModes(t *testing.T) {
	want := registrylessRead(t, "expected_helm_create.yaml")
	infile := registrylessPath("helm_create.yaml")
	registrylessChildMustPass(t, want, "--provenance=false", "--tagsource", registrylessListL1, "--infile", infile, "--parsemode", "strict")
	registrylessChildMustPass(t, want, "--provenance=false", "--tagsource", registrylessListL1, "--infile", infile, "--parsemode", "simple")

	code, stdout, stderr := runRegistrylessChild(t, "--provenance=false", "--tagsource", registrylessListL1, "--infile", registrylessPath("unknown.yaml"), "--parsemode", "strict")
	if code != 1 {
		t.Fatalf("unknown.yaml: want exit 1, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if want := "Parse mode is set to 'strict' and cannot find artifact in substitution map:"; !strings.Contains(stdout, want) {
		t.Fatalf("unknown.yaml: stdout must contain %q, got %q", want, stdout)
	}
}

// registrylessValue is <top>.image.<key> of parsed values, or nil
func registrylessValue(values map[string]interface{}, top string, key string) interface{} {
	block, _ := values[top].(map[string]interface{})
	image, _ := block["image"].(map[string]interface{})
	return image[key]
}

// registrylessJoin is what a joiner renders for one block of a parsed output
type registrylessJoin struct {
	top, text, name, tag, digest string
}

// T-4910: what a joiner renders (repository, a colon and tag; with a digest: or sha: line, then @ and
// the digest) is a reference the TPF-382 parser accepts, with the listed name and digest.
func TestReplaceTagsRegistrylessJoinParses(t *testing.T) {
	express := "docker.io/taleodor/mafia-express"
	vue := "docker.io/taleodor/mafia-vue"
	redis := "docker.io/library/redis"
	for _, c := range []struct {
		name   string
		output string
		joins  []registrylessJoin
	}{
		{"T-4900", registrylessL1("helm_create.yaml"), nil},
		{"T-4901", registrylessL1("spellings.yaml"), []registrylessJoin{
			{"a", "taleodor/mafia-express:21.08.3@" + registrylessE, express, "21.08.3", registrylessE},
			{"b", "taleodor/mafia-vue:21.08.10@" + registrylessV, vue, "21.08.10", registrylessV},
			{"c", "redis:6.2.4@" + registrylessC, redis, "6.2.4", registrylessC},
			{"d", "library/redis:6.2.4@" + registrylessC, redis, "6.2.4", registrylessC},
			{"e", "docker.io/library/redis:6.2.4@" + registrylessC, redis, "6.2.4", registrylessC},
			{"f", "index.docker.io/taleodor/mafia-vue:21.08.10@" + registrylessV, vue, "21.08.10", registrylessV},
		}},
		{"T-4902", registrylessL2("list_cases.yaml"), []registrylessJoin{
			{"app", "registry.example.com/team/app:2.0@" + registrylessD("a"), "registry.example.com/team/app", "2.0", registrylessD("a")},
			{"notag", "example/notag:v7@" + registrylessD("b"), "docker.io/example/notag", "v7", registrylessD("b")},
			{"same", "example/same:3.1@" + registrylessD("e"), "docker.io/example/same", "3.1", registrylessD("e")},
			{"pinned", "example/same:3.1@" + registrylessD("e"), "docker.io/example/same", "3.1", registrylessD("e")},
		}},
		{"T-4903", registrylessL2("digest_lines.yaml"), []registrylessJoin{
			{"one", "example/numeric:1.10@" + registrylessD("f"), "docker.io/example/numeric", "1.10", registrylessD("f")},
			{"two", "example/numeric:1.10@" + registrylessD("f"), "docker.io/example/numeric", "1.10", registrylessD("f")},
			{"three", "example/notag:v7@" + registrylessD("b"), "docker.io/example/notag", "v7", registrylessD("b")},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var values map[string]interface{}
			if err := yaml.Unmarshal([]byte(c.output), &values); err != nil {
				t.Fatalf("the output is not YAML: %v", err)
			}
			joins := c.joins
			if joins == nil {
				// T-4900: the helm create block stands at the top level
				image, _ := values["image"].(map[string]interface{})
				values = map[string]interface{}{"top": map[string]interface{}{"image": image}}
				joins = []registrylessJoin{{"top", "taleodor/mafia-express:21.08.3@" + registrylessE, express, "21.08.3", registrylessE}}
			}
			for _, j := range joins {
				repository, _ := registrylessValue(values, j.top, "repository").(string)
				tag, _ := registrylessValue(values, j.top, "tag").(string)
				text := repository + ":" + tag
				if digest, ok := registrylessValue(values, j.top, "digest").(string); ok {
					text += "@" + digest
				} else if sha, ok := registrylessValue(values, j.top, "sha").(string); ok {
					text += "@sha256:" + sha
				}
				if text != j.text {
					t.Fatalf("%s: joined text %q, want %q", j.top, text, j.text)
				}
				ref, ok := cmd.ParseImageReference(text)
				if !ok {
					t.Fatalf("%s: %q does not parse", j.top, text)
				}
				if ref.Name != j.name || ref.Tag != j.tag || ref.Digest != j.digest {
					t.Fatalf("%s: parsed %+v, want name %s tag %s digest %s", j.top, ref, j.name, j.tag, j.digest)
				}
			}
		})
	}
}

// T-4911: a block at the start and at the end of a file; line ends as replacetags writes them.
func TestReplaceTagsRegistrylessLineEnds(t *testing.T) {
	want := "image:\n  repository: taleodor/mafia-express\n  tag: \"21.08.3@" + registrylessE + "\"\n"
	dir := t.TempDir()
	for name, text := range map[string]string{
		"crlf.yaml":        "image:\r\n  repository: taleodor/mafia-express\r\n  tag: latest\r\n",
		"no_last_end.yaml": "image:\n  repository: taleodor/mafia-express\n  tag: latest",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := registrylessReplace(registrylessListL1, "cyclonedx", path); got != want {
				t.Fatalf("want %q, got %q", want, got)
			}
		})
	}
}

// T-4912: the form's output is a block strict parse reads, and the form writes it again unchanged.
func TestReplaceTagsRegistrylessOwnOutputPassesStrict(t *testing.T) {
	want := registrylessRead(t, "expected_helm_create.yaml")
	registrylessChildMustPass(t, want, "--provenance=false", "--tagsource", registrylessListL1, "--infile", registrylessPath("expected_helm_create.yaml"), "--parsemode", "strict")
}

// T-4913: a block the form claims in the default mode is refused by strict parse when the block rule
// of strict parse does not read it (fail closed); this also pins that the rule is on the base.
func TestReplaceTagsRegistrylessStrictFailsClosed(t *testing.T) {
	code, stdout, stderr := runRegistrylessChild(t, "--provenance=false", "--tagsource", registrylessListL1, "--infile", registrylessPath("spellings.yaml"), "--parsemode", "strict")
	if code != 1 {
		t.Fatalf("want exit 1, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if want := "cannot read this line of an image block: \n\t" + `repository: "taleodor/mafia-vue"` + "\n"; !strings.HasSuffix(stdout, want) {
		t.Fatalf("stdout must end with %q, got %q", want, stdout)
	}
	if strings.Contains(stdout, "sha256:") {
		t.Fatalf("stdout must hold no sha256:, got %q", stdout)
	}
}
