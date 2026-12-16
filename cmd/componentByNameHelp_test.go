package cmd

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// The component by name help texts: a component may be addressed by its name on the calls that take
// a uuid or a unique name, and the calls that stay uuid-only must not suggest a name.

var nameWord = regexp.MustCompile(`(?i)\bname\b`)

func flagUsage(t *testing.T, cmd *cobra.Command, flag string) string {
	t.Helper()
	f := cmd.Flag(flag)
	if f == nil {
		t.Fatalf("%s has no flag --%s", cmd.Name(), flag)
	}
	return f.Usage
}

func assertASCII(t *testing.T, what, text string) {
	t.Helper()
	for i := 0; i < len(text); i++ {
		if text[i] > 0x7f {
			t.Errorf("%s holds a non-ASCII byte at %d: %q", what, i, text)
			return
		}
	}
}

func TestComponentFlagOfCallsThatTakeANameSaysSo(t *testing.T) {
	for _, cmd := range []*cobra.Command{getVersionCmd, addreleaseCmd, pullRequestUpsertCmd, synchronizeBranchesCmd} {
		usage := flagUsage(t, cmd, "component")
		if !nameWord.MatchString(usage) {
			t.Errorf("%s --component does not mention a name: %s", cmd.Name(), usage)
		}
		assertASCII(t, cmd.Name()+" --component", usage)
	}
}

func TestComponentFlagOfUuidOnlyCallsDoesNotSuggestAName(t *testing.T) {
	for _, cmd := range []*cobra.Command{addArtifactCmd, addODeliverableCmd, approveReleaseCmd} {
		usage := flagUsage(t, cmd, "component")
		if nameWord.MatchString(usage) {
			t.Errorf("%s --component takes a uuid only but mentions a name: %s", cmd.Name(), usage)
		}
	}
}

func TestAddArtifactExamplesPassAComponentUuid(t *testing.T) {
	if strings.Contains(addArtifactCmd.Long, `--component "my-component"`) {
		t.Error("an addartifact example passes a component name, which the call does not take")
	}
	if got := strings.Count(addArtifactCmd.Long, `--component "<component-uuid>"`); got != 6 {
		t.Errorf("addartifact examples with a component uuid placeholder: got %d, want 6", got)
	}
}

func TestCreateComponentFlagsDescribeCreationByName(t *testing.T) {
	for _, cmd := range []*cobra.Command{getVersionCmd, addreleaseCmd} {
		name := flagUsage(t, cmd, "createcomponent-name")
		if !strings.Contains(name, "refused") {
			t.Errorf("%s --createcomponent-name does not say a different value is refused: %s", cmd.Name(), name)
		}
		create := flagUsage(t, cmd, "createcomponent")
		if !strings.Contains(create, "--component") || !strings.Contains(create, "--vcsuri") {
			t.Errorf("%s --createcomponent does not name its two lookups: %s", cmd.Name(), create)
		}
		assertASCII(t, cmd.Name()+" --createcomponent", create)
		assertASCII(t, cmd.Name()+" --createcomponent-name", name)
	}
}

func TestPullRequestUpsertTextsDescribeANameReference(t *testing.T) {
	component := flagUsage(t, pullRequestUpsertCmd, "component")
	if !strings.Contains(component, "An unknown name is an error") {
		t.Errorf("pullrequest upsert --component does not say an unknown name is an error: %s", component)
	}
	vcsuri := flagUsage(t, pullRequestUpsertCmd, "vcsuri")
	if !strings.Contains(vcsuri, "With a component name it must be that component's repository") {
		t.Errorf("pullrequest upsert --vcsuri does not tie a name to its repository: %s", vcsuri)
	}
	assertASCII(t, "pullrequest upsert --vcsuri", vcsuri)
	long := strings.Join(strings.Fields(pullRequestUpsertCmd.Long), " ")
	if !strings.Contains(long, "supply either --component (UUID or name) or --vcsuri / --repo-path.") {
		t.Errorf("pullrequest upsert long text does not say a name is accepted: %s", long)
	}
}

func TestChangedCommandsKeepASCIIUsages(t *testing.T) {
	for _, cmd := range []*cobra.Command{getVersionCmd, addreleaseCmd, pullRequestUpsertCmd, synchronizeBranchesCmd, addArtifactCmd} {
		// Long texts keep the dash characters they already had; only the lines this change wrote are checked.
		for _, line := range strings.Split(cmd.Long, "\n") {
			if strings.Contains(line, "--component") {
				assertASCII(t, cmd.Name()+" long text line", line)
			}
		}
		for _, name := range []string{"component", "createcomponent", "createcomponent-name", "vcsuri"} {
			if f := cmd.Flag(name); f != nil {
				assertASCII(t, cmd.Name()+" --"+name, f.Usage)
			}
		}
	}
}

func TestReadmeDescribesSeveralComponentsInOneFolder(t *testing.T) {
	raw, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := strings.Join(strings.Fields(string(raw)), " ")
	for _, want := range []string{
		"**Several artifacts from one folder**: give each its own component and name it with `--component`:",
		"Without `--component`, `--vcsuri` and `--repo-path` name one component only while a single component is bound to that path.",
		"An unknown name is an error; the pull request is not registered by repository instead.",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("README lacks: %s", want)
		}
	}
}
