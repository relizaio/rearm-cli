package cmd

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// FDAW-280 C2: a default run sends the existing operation and no includeDevClassifiedComponents key;
// --includedevclassified sends the WithDev operation with includeDevClassifiedComponents: true.

func TestIncludeDevClassifiedPicksTheWithDevOperationForExportAndScore(t *testing.T) {
	cases := []struct {
		name      string
		newCmd    func() *cobra.Command
		answer    map[string]interface{}
		args      []string
		defaultOp string
		withDevOp string
	}{
		{"export JSON", newExportReleaseBomCmd, exportAnswer(releaseBomDoc), []string{"--releaseid", "r-1"},
			"ReleaseSbomExportProgrammatic", "ReleaseSbomExportProgrammaticWithDev"},
		{"export CSV", newExportReleaseBomCmd, exportAnswer(releaseBomDoc), []string{"--releaseid", "r-1", "--mediatype", "CSV"},
			"ReleaseSbomExportProgrammatic", "ReleaseSbomExportProgrammaticWithDev"},
		{"export EXCEL", newExportReleaseBomCmd, exportAnswer("d29ya2Jvb2s="), []string{"--releaseid", "r-1", "--mediatype", "EXCEL", "--outfile", t.TempDir() + "/w.xlsx"},
			"ReleaseSbomExportProgrammatic", "ReleaseSbomExportProgrammaticWithDev"},
		{"score", newScoreReleaseBomCmd, scoreAnswer(`{"reportVersion":1}`), []string{"--releaseid", "r-1", "--profile", "cisa-2026"},
			"ReleaseSbomScoreProgrammatic", "ReleaseSbomScoreProgrammaticWithDev"},
	}
	for _, c := range cases {
		s, _ := releaseBomWorld(t, c.answer)
		if _, stderr, code := runReleaseBomCmd(t, c.newCmd, c.args...); code != 0 {
			t.Fatalf("%s default: exit %d: %s", c.name, code, stderr)
		}
		calls := s.calls()
		if len(calls) != 1 || calls[0].OperationName != c.defaultOp {
			t.Fatalf("%s default: want one %s, got %+v", c.name, c.defaultOp, calls)
		}
		if _, has := calls[0].Variables["includeDevClassifiedComponents"]; has {
			t.Fatalf("%s default: the switch is not sent, got %v", c.name, calls[0].Variables)
		}
		defaults := calls[0].Variables

		s, _ = releaseBomWorld(t, c.answer)
		if _, stderr, code := runReleaseBomCmd(t, c.newCmd, append(append([]string(nil), c.args...), "--includedevclassified")...); code != 0 {
			t.Fatalf("%s with the flag: exit %d: %s", c.name, code, stderr)
		}
		calls = s.calls()
		if len(calls) != 1 || calls[0].OperationName != c.withDevOp {
			t.Fatalf("%s with the flag: want one %s, got %+v", c.name, c.withDevOp, calls)
		}
		want := map[string]interface{}{"includeDevClassifiedComponents": true}
		for k, v := range defaults {
			want[k] = v
		}
		if !jsonEqual(t, want, calls[0].Variables) {
			t.Fatalf("%s with the flag: the defaults plus the switch:\nwant %v\ngot  %v", c.name, want, calls[0].Variables)
		}
	}
}

func TestIncludeDevClassifiedFalseIsTheDefault(t *testing.T) {
	s, _ := releaseBomWorld(t, exportAnswer(releaseBomDoc))
	if _, stderr, code := runReleaseBomCmd(t, newExportReleaseBomCmd, "--releaseid", "r-1", "--includedevclassified=false"); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	calls := s.calls()
	if calls[0].OperationName != "ReleaseSbomExportProgrammatic" {
		t.Fatalf("the default operation, got %s", calls[0].OperationName)
	}
	if _, has := calls[0].Variables["includeDevClassifiedComponents"]; has {
		t.Fatalf("false sends nothing, got %v", calls[0].Variables)
	}
}

// FDAW-284 round 2: the flag help and the README row are the design 3.8 texts, byte for byte.
func TestIncludeDevClassifiedTextsAreDesign38(t *testing.T) {
	const help = "Include components the organization classified Dev (left out by default)"
	const row = "- **--includedevclassified** - include components the organization classified Dev; they are left out by default (default `false`)."
	for name, newCmd := range map[string]func() *cobra.Command{"export": newExportReleaseBomCmd, "score": newScoreReleaseBomCmd} {
		f := newCmd().Flags().Lookup("includedevclassified")
		if f == nil || f.Usage != help {
			t.Fatalf("%s flag help: want %q, got %+v", name, help, f)
		}
	}
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(strings.Split(string(readme), "\n"), row) {
		t.Fatalf("README.md has no line equal to %q", row)
	}
}
