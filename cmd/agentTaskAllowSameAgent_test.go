package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

// task allow-same-agent (task TPF-392, design TPF-390 3.7, test T-5341).

const allowTaskUuid = "2b7d3c55-55a1-4c0e-9d0e-1f00000a0392"

// allowServer records each operation with its variables and answers the allowance with a task, a refusal, or an
// older server's validation error.
type allowServer struct {
	mu     sync.Mutex
	ops    []string
	vars   []map[string]any
	answer string // "", "refuse" or "undefined"
}

func (a *allowServer) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		a.mu.Lock()
		a.ops = append(a.ops, req.OperationName)
		a.vars = append(a.vars, req.Variables)
		a.mu.Unlock()
		switch a.answer {
		case "refuse":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": nil, "errors": []any{map[string]any{
				"message": "The same-agent rule is lifted on a QUEUED task; TPF-1 is ASSIGNED"}}})
		case "undefined":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": nil, "errors": []any{map[string]any{
				"message":    "Validation error (FieldUndefined@[agentTaskAllowSameAgentProgrammatic]) : Field 'agentTaskAllowSameAgentProgrammatic' in type 'Mutation' is undefined",
				"extensions": map[string]any{"classification": "ValidationError"}}}})
		default:
			task := map[string]any{"uuid": allowTaskUuid, "key": "TPF-1", "status": "QUEUED", "role": "tester",
				"sameAgentAllowance": map[string]any{"role": "tester", "reason": "why"}}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"agentTaskAllowSameAgentProgrammatic": task}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAllowSameAgentIsATaskVerbWithRequiredSessionAndReason(t *testing.T) {
	if agentTaskAllowSameAgentCmd.Parent() != agentTaskCmd {
		t.Fatal("allow-same-agent is not under `agent task`")
	}
	for _, name := range []string{"session", "reason"} {
		f := agentTaskAllowSameAgentCmd.PersistentFlags().Lookup(name)
		if f == nil {
			t.Fatalf("allow-same-agent has no --%s", name)
		}
		if _, ok := f.Annotations[cobra.BashCompOneRequiredFlag]; !ok {
			t.Errorf("--%s is not required", name)
		}
	}
	if _, ok := taskKeyCommands[agentTaskAllowSameAgentCmd]; !ok {
		t.Error("allow-same-agent does not take a task key")
	}
}

// T-5341 (a): the mutation carries the task, the seat's session and the reason, and the task is printed.
func TestAllowSameAgentSendsTheTaskSessionAndReason(t *testing.T) {
	withStateDir(t)
	a := &allowServer{}
	useFake(t, a.serve(t))
	t.Cleanup(func() { allowSameAgentReason, compactJson = "", false })
	taskSessionUuid, allowSameAgentReason, compactJson = "S", "why", true
	out := captureStdout(t, func() { agentTaskAllowSameAgentCmd.Run(agentTaskAllowSameAgentCmd, []string{allowTaskUuid}) })
	if len(a.ops) != 1 || a.ops[0] != "AgentTaskAllowSameAgentProgrammatic" {
		t.Fatalf("sent %v", a.ops)
	}
	want := map[string]any{"taskUuid": allowTaskUuid, "sessionUuid": "S", "reason": "why"}
	for k, v := range want {
		if a.vars[0][k] != v {
			t.Errorf("variable %s = %v, want %v", k, a.vars[0][k], v)
		}
	}
	if len(a.vars[0]) != 3 {
		t.Errorf("variables %v: the server derives the role, the agent and the sign-off", a.vars[0])
	}
	var task map[string]any
	if err := json.Unmarshal([]byte(out), &task); err != nil || task["key"] != "TPF-1" {
		t.Errorf("printed %q (%v)", out, err)
	}
}

// T-5341 (b): without --reason it is a usage error, and nothing is sent.
func TestAllowSameAgentWithoutAReasonSendsNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	withStateDir(t)
	a := &allowServer{}
	useFake(t, a.serve(t))
	t.Cleanup(func() { rootCmd.SetArgs(nil); allowSameAgentReason = "" })
	// An earlier test of the process may have parsed --reason on this command: cobra keeps that.
	for _, name := range []string{"reason", "session"} {
		f := agentTaskAllowSameAgentCmd.PersistentFlags().Lookup(name)
		_ = f.Value.Set("")
		f.Changed = false
	}
	rootCmd.SetArgs([]string{"agent", "task", "allow-same-agent", allowTaskUuid, "--session", "S"})
	var err error
	_ = captureStderr(t, func() { _ = captureStdout(t, func() { err = rootCmd.Execute() }) })
	if err == nil || !strings.Contains(err.Error(), `"reason"`) {
		t.Errorf("error %v, want the required reason", err)
	}
	if len(a.ops) != 0 {
		t.Errorf("sent %v without a reason", a.ops)
	}
}

// T-5341 (c, d): a refusal prints the server's message on stderr and exits 1; so does an older server.
func TestAllowSameAgentRefusedExitsOne(t *testing.T) {
	if url := os.Getenv("REARM_TEST_ALLOW_SAME_AGENT"); url != "" {
		c, err := rearm.New(url, "id", "secret", rearm.WithoutTokenExchange())
		if err != nil {
			os.Exit(3)
		}
		apiClient = c
		rootCmd.SetArgs([]string{"agent", "task", "allow-same-agent", allowTaskUuid, "--session", "S", "--reason", "why"})
		_ = rootCmd.Execute()
		os.Exit(0)
	}
	for _, answer := range []string{"refuse", "undefined"} {
		a := &allowServer{answer: answer}
		srv := a.serve(t)
		child := exec.Command(os.Args[0], "-test.run=^TestAllowSameAgentRefusedExitsOne$")
		child.Dir = t.TempDir()
		child.Env = append(os.Environ(), "REARM_TEST_ALLOW_SAME_AGENT="+srv.URL,
			"HOME="+t.TempDir(), "XDG_STATE_HOME="+t.TempDir(), "REARM_URL="+srv.URL)
		var stdout, stderr strings.Builder
		child.Stdout, child.Stderr = &stdout, &stderr
		err := child.Run()
		exit, _ := err.(*exec.ExitError)
		if exit == nil || exit.ExitCode() != 1 {
			t.Errorf("%s: exit %v, want 1; stderr %s", answer, err, stderr.String())
		}
		if answer == "refuse" && !strings.Contains(stderr.String(), "The same-agent rule is lifted on a QUEUED task; TPF-1 is ASSIGNED") {
			t.Errorf("refuse: stderr %q does not carry the server's message", stderr.String())
		}
		if strings.Contains(stdout.String(), "TPF-1") {
			t.Errorf("%s: a refusal reached stdout: %s", answer, stdout.String())
		}
		if len(a.ops) != 1 || a.ops[0] != "AgentTaskAllowSameAgentProgrammatic" {
			t.Errorf("%s: sent %v", answer, a.ops)
		}
	}
}
