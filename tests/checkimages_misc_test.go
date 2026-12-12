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
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// devops checkimages, mutation round (task TPF-384): usage errors of the sources that ask a
// server (run in a child, so that going on to ask is a wrong exit code and not the end of the test
// binary), the refusal line, the table of workloads beyond its nine pairs, the lists that are not
// read, the limit of the read, and the closing of the rendered file.

// cxServerSourceUsage: every case is a usage error before any server is asked; the child has no
// server address, so a call that went on would end with exit 1.
func TestCheckImagesUsageOfServerSourcesEndsBeforeTheServer(t *testing.T) {
	ciMaybeChild()
	pass := ciPath("pass.yaml")
	for _, c := range []struct {
		args []string
		line string
	}{
		{[]string{"--product", "p", "--version", "1", "--instance", "i"}, cmErrMany},
		{[]string{"--product", "p", "--version", "1", "--instanceuri", "u"}, cmErrMany},
		{[]string{"--instance", "i", "--version", "1"}, cmErrEnv},
		{[]string{"--instance", "i", "--env", "E"}, cmErrEnv},
		{[]string{"--instanceuri", "u", "--env", "E"}, cmErrEnv},
		{[]string{"--instanceuri", "u", "--version", "1"}, cmErrEnv},
		{[]string{"--apikeyid", "INSTANCE__k", "--version", "1"}, cmErrEnv},
		{[]string{"--apikeyid", "CLUSTER__k", "--env", "E"}, cmErrEnv},
		{[]string{"--apikeyid", "OTHER__k"}, cmErrNone},
		{[]string{"--apikeyid", "xINSTANCE__k"}, cmErrNone},
		{[]string{"--apikeyid", "xCLUSTER__k"}, cmErrNone},
		{[]string{"--apikeyid", "INSTANCE_k"}, cmErrNone},
		{[]string{"--apikeyid", "CLUSTER_k"}, cmErrNone},
		{[]string{"--apikeyid", "instance__k"}, cmErrNone},
		{[]string{"--apikeyid", "cluster__k"}, cmErrNone},
		{[]string{"--apikeyid", "k__INSTANCE__"}, cmErrNone},
		{[]string{"--product", "p"}, cmErrProduct},
		{[]string{"--product", "p", "--version", "1", "--env", "E"}, cmErrProduct},
		{[]string{"--product", "p", "--version", "1", "--passthrough"}, cmErrPass},
		{[]string{"--product", "p", "--env", "E", "--resultfile", "r"}, cmErrResult},
		{[]string{"--instance", "i", "--passthrough"}, cmErrPass},
		{[]string{"--instance", "i", "--resultfile", "r"}, cmErrResult},
		{[]string{"--apikeyid", "CLUSTER__k", "--passthrough"}, cmErrPass},
		{[]string{"--apikeyid", "INSTANCE__k", "--resultfile", "r"}, cmErrResult},
	} {
		args := append([]string{"devops", "checkimages", "--rendered", pass, "--format", "json"}, c.args...)
		r := ciChild(t, "TestCheckImagesUsageOfServerSourcesEndsBeforeTheServer", args, nil)
		cmWant(t, strings.Join(c.args, " "), r, 2, "", c.line+"\n")
	}
}

// The refusal line of the passthrough form counts the images that failed, not the images read and
// not the failures listed.
func TestCheckImagesRefusalLineCountsTheFailedImages(t *testing.T) {
	api, mafia := "registry.example.com/team/api@"+ciD("a"), "taleodor/mafia-express@"+ciD("b")
	for want, images := range map[int][]string{1: {api, mafia, "unlisted/one:1"}, 2: {api, "unlisted/one:1", "unlisted/two:1"}, 3: {"unlisted/one:1", "x:y", mafia + "0", api}} {
		dir := t.TempDir()
		rendered := filepath.Join(dir, "in.yaml")
		if err := os.WriteFile(rendered, []byte(ciPod("p", images...)), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := cmd.RunCheckImages(ciPassthrough(rendered, filepath.Join(dir, "result.json")), nil, &stdout, &stderr)
		line := fmt.Sprintf("Error: the image check failed (failed: %d); no manifest was passed on\n", want)
		if code != 3 || stdout.Len() != 0 || stderr.String() != line {
			t.Fatalf("%d images, %d failed: exit %d, stdout %q, stderr %q", len(images), want, code, stdout.String(), stderr.String())
		}
	}
}

// A path of blanks is a path: the file is not there, and that is exit 1, not a missing flag.
func TestCheckImagesBlankRenderedPathIsAPath(t *testing.T) {
	r := ciRunWith(ciOpts("  ", cmd.CheckImagesFormatJSON), nil)
	if r.code != 1 || r.stdout != "" || !strings.HasPrefix(r.stderr, "Error: cannot read the rendered manifests: open   : ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
}

// A list that is not one of the three container lists is not read, whatever the name of an entry.
func TestCheckImagesOtherListsAreNotContainers(t *testing.T) {
	in := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  sidecars:\n  - name: s\n    image: unlisted/s:1\n  initcontainers:\n  - name: i\n    image: unlisted/i:1\n  Containers:\n  - name: c\n    image: unlisted/c:1\n  containerList:\n  - image: unlisted/l:1\n"
	r := ciStdin(in, cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 0 || d.Images != 0 || d.ContainersWithoutImage != 0 || d.Failed != 0 {
		t.Fatalf("exit %d, %+v", r.code, d)
	}
}

// Besides the nine pairs of the table no pair is a built-in workload, whatever the kind and the
// group: a pattern text is an image in the nine and a pattern not checked in every other.
func TestCheckImagesNoOtherPairIsABuiltInWorkload(t *testing.T) {
	table := map[[2]string]bool{{"", "Pod"}: true, {"", "PodTemplate"}: true, {"", "ReplicationController"}: true, {"apps", "Deployment"}: true,
		{"apps", "StatefulSet"}: true, {"apps", "DaemonSet"}: true, {"apps", "ReplicaSet"}: true, {"batch", "Job"}: true, {"batch", "CronJob"}: true}
	groups := []string{"", "apps", "batch", "argoproj.io", "tekton.dev", "networking.k8s.io", "policy", "autoscaling", "extensions", "rbac.authorization.k8s.io", "serving.knative.dev"}
	kinds := []string{"Pod", "PodTemplate", "ReplicationController", "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Service", "Rollout",
		"Namespace", "ConfigMap", "Secret", "Node", "ServiceAccount", "Ingress", "PodDisruptionBudget", "HorizontalPodAutoscaler", "Application", "Workflow", "TaskRun",
		"PipelineRun", "Kustomization", "HelmRelease", "Event", "Endpoints", "PersistentVolumeClaim", "NetworkPolicy", "ClusterRole", "Pods", "Deployments", "ReplicationControllers"}
	var in strings.Builder
	builtIn, total := 0, 0
	for _, g := range groups {
		for _, k := range kinds {
			apiVersion := "v1"
			if g != "" {
				apiVersion = g + "/v1"
			}
			if total > 0 {
				in.WriteString("---\n")
			}
			total++
			if table[[2]string{g, k}] {
				builtIn++
			}
			fmt.Fprintf(&in, "apiVersion: %s\nkind: %s\nmetadata:\n  name: n\nspec:\n  containers:\n  - name: c\n    image: \"a*b\"\n", apiVersion, k)
		}
	}
	r := ciStdin(in.String(), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if builtIn != 9 || d.Images != 9 || d.Failed != 9 || d.PatternsNotChecked != total-9 || d.Documents != total {
		t.Fatalf("images %d, failed %d, patterns %d, documents %d of %d", d.Images, d.Failed, d.PatternsNotChecked, d.Documents, total)
	}
}

// One character, and a long text, with a pattern character are patterns.
func TestCheckImagesShortAndLongPatterns(t *testing.T) {
	images := []string{"*", "?", "!", "|", "&", "<", ">", "*" + strings.Repeat("a", 300), strings.Repeat("a", 300) + "?", strings.Repeat("a", 70) + "|" + strings.Repeat("b", 70)}
	r := ciStdin(cbWidget(images), cmd.CheckImagesFormatJSON)
	d := ciDecode(t, r.stdout)
	if r.code != 0 || d.PatternsNotChecked != len(images) || d.Images != 0 {
		t.Fatalf("exit %d, patterns %d, images %d", r.code, d.PatternsNotChecked, d.Images)
	}
	r = ciStdin(cbWidget([]string{strings.Repeat("a", 300)}), cmd.CheckImagesFormatJSON)
	d = ciDecode(t, r.stdout)
	if r.code != 3 || d.PatternsNotChecked != 0 || d.Images != 1 || d.Failed != 1 {
		t.Fatalf("a long text without a pattern character: exit %d, %+v", r.code, d)
	}
}

// The raw result carries every key of a failure, the empty ones too.
func TestCheckImagesFailureKeysAreAllThere(t *testing.T) {
	r := ciStdin("- 1\n", cmd.CheckImagesFormatJSON)
	want := `"failures":[{"reason":"UNREADABLE_DOCUMENT","image":"","obomDigests":[],"document":1,"objectKind":"","objectNamespace":"","objectName":"","path":"","container":""}]}` + "\n"
	if r.code != 3 || !strings.HasSuffix(r.stdout, want) {
		t.Fatalf("exit %d, stdout %q", r.code, r.stdout)
	}
	r = ciStdin("apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\nspec:\n  containers:\n  - name: c\n    image: 5\n", cmd.CheckImagesFormatJSON)
	want = `"failures":[{"reason":"BAD_REFERENCE","image":"","obomDigests":[],"document":1,"objectKind":"Pod","objectNamespace":"","objectName":"p","path":"spec.containers[0]","container":"c"}]}` + "\n"
	if r.code != 3 || !strings.HasSuffix(r.stdout, want) {
		t.Fatalf("exit %d, stdout %q", r.code, r.stdout)
	}
}

// The read ends at the limit: a reader that never ends is read for 64 MiB and one byte, no more.
type cxEndless struct{ served int }

func (e *cxEndless) Read(p []byte) (int, error) {
	if e.served > 96<<20 {
		return 0, errors.New("the endless reader was read too far")
	}
	for i := range p {
		p[i] = '#'
	}
	e.served += len(p)
	return len(p), nil
}

func TestCheckImagesReadStopsAtTheLimit(t *testing.T) {
	var stdout, stderr bytes.Buffer
	in := &cxEndless{}
	code := cmd.RunCheckImages(ciOpts("-", cmd.CheckImagesFormatJSON), in, &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || stderr.String() != "Error: the rendered manifests are larger than 67108864 bytes\n" || in.served > 67108865 {
		t.Fatalf("exit %d, stdout %q, stderr %q, served %d", code, stdout.String(), stderr.String(), in.served)
	}
}

// The rendered file is closed when the run ends: no descriptor stays open after a run.
func TestCheckImagesRenderedFileIsClosed(t *testing.T) {
	count := func() int {
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Skip("no /proc/self/fd")
		}
		return len(entries)
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	before := count()
	for i := 0; i < 20; i++ {
		ciRunWith(ciOpts(ciPath("pass.yaml"), cmd.CheckImagesFormatJSON), nil)
	}
	if after := count(); after != before {
		t.Fatalf("%d descriptors open before, %d after 20 runs", before, after)
	}
}
