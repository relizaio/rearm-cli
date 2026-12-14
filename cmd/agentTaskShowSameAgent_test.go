package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
)

// The task show lines of the same-agent rule (task TPF-392, design TPF-390 3.5, test T-5348).

// showServer answers task show with task; as an older server it refuses a read that selects notTaken.
type showServer struct {
	mu      sync.Mutex
	queries []string
	older   bool
	task    map[string]any
}

func (s *showServer) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		s.queries = append(s.queries, req.Query)
		s.mu.Unlock()
		if s.older && strings.Contains(req.Query, "notTaken") {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": nil, "errors": []any{map[string]any{
				"message":    "Validation error (FieldUndefined@[agentTaskProgrammatic/notTaken]) : Field 'notTaken' in type 'AgentTask' is undefined",
				"extensions": map[string]any{"classification": "ValidationError"}}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"agentTaskProgrammatic": s.task, "agentTasksByUuidProgrammatic": []any{s.task}}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (s *showServer) show(t *testing.T) (string, string) {
	t.Helper()
	var stdout string
	stderr := captureStderr(t, func() {
		stdout = captureStdout(t, func() { agentTaskShowCmd.Run(agentTaskShowCmd, []string{str(s.task["uuid"])}) })
	})
	return stdout, stderr
}

const (
	notTakenBarredMessage = "Not being taken: the only active tester seat belongs to the agent that made the last sign-off" +
		" (tester, 2026-12-11T23:46:00Z), and tester requires a distinct agent. The coordinator seat or a person with" +
		" write access to the board can allow it (rearm agent task allow-same-agent), or a seat of another agent can take it."
	notTakenSeatMessage = "Not being taken: no tester seat has polled this board in the last 15 minutes. The agent that made" +
		" the last sign-off (tester, 2026-12-11T23:46:00Z) may not take it unless allowed (rearm agent task allow-same-agent)."
)

func allowanceOf(reason string) map[string]any {
	return map[string]any{"role": "tester", "roleUuid": "r-tester", "agent": "a-b", "againstSignedOffAt": "2026-12-11T23:46:00Z",
		"grantedBy": map[string]any{"kind": "SESSION", "uuid": "seat", "name": "coordinator"}, "grantedAt": "2026-12-12T14:02:00Z",
		"reason": reason}
}

func sameAgentTask(notTaken map[string]any, standing map[string]any, signOffs ...map[string]any) map[string]any {
	so := []any{}
	for _, s := range signOffs {
		so = append(so, s)
	}
	return map[string]any{"uuid": "2b7d3c55-55a1-4c0e-9d0e-1f00000a5348", "key": "TPF-5", "status": "QUEUED", "role": "tester",
		"notTaken": notTaken, "sameAgentAllowance": standing, "signOffs": so}
}

// T-5348: the completed read, its three lines on stderr, and stdout the served JSON.
func TestTaskShowPrintsTheSameAgentLines(t *testing.T) {
	withStateDir(t)
	resetBarred(t)
	for _, c := range []struct {
		name     string
		notTaken map[string]any
		want     string
	}{
		{"barred", map[string]any{"reason": "SAME_AGENT_BARRED", "role": "tester", "barStands": true, "message": notTakenBarredMessage}, notTakenBarredMessage},
		{"no seat", map[string]any{"reason": "NO_ACTIVE_SEAT", "role": "tester", "barStands": true, "message": notTakenSeatMessage}, notTakenSeatMessage},
	} {
		s := &showServer{task: sameAgentTask(c.notTaken, nil)}
		useFake(t, s.serve(t))
		stdout, stderr := s.show(t)
		if stderr != "TPF-5: "+c.want+"\n" {
			t.Errorf("%s: stderr %q", c.name, stderr)
		}
		var read map[string]any
		if err := json.Unmarshal([]byte(stdout), &read); err != nil {
			t.Fatalf("%s: stdout is not the task JSON: %v", c.name, err)
		}
		if nt, _ := read["notTaken"].(map[string]any); nt["reason"] != c.notTaken["reason"] {
			t.Errorf("%s: stdout notTaken %v", c.name, read["notTaken"])
		}
		if len(s.queries) != 1 {
			t.Fatalf("%s: %d requests", c.name, len(s.queries))
		}
		q := strings.Join(strings.Fields(s.queries[0]), " ")
		for _, w := range []string{"notTaken { reason role queuedSince barStands lastSignOffRole lastSignOffAt alertedAt message }",
			"sameAgentAllowance { role roleUuid agent againstSignedOffAt grantedBy { ...ActorFields } grantedAt reason } statusHistory {",
			"signOffs { sameAgentAllowance { role roleUuid agent againstSignedOffAt grantedBy { ...ActorFields } grantedAt reason }"} {
			if !strings.Contains(q, w) {
				t.Errorf("%s: the read does not select %q", c.name, w)
			}
		}
	}

	signedUnder := map[string]any{"role": "tester", "signedOffAt": "2026-12-12T15:00:00Z", "outcome": "PASSED",
		"sameAgentAllowance": allowanceOf("more tests after the lift")}
	plain := map[string]any{"role": "tester", "signedOffAt": "2026-12-11T23:46:00Z", "outcome": "PASSED"}
	s := &showServer{task: sameAgentTask(nil, allowanceOf("the operator asked for more tests"), plain, signedUnder)}
	useFake(t, s.serve(t))
	_, stderr := s.show(t)
	want := "TPF-5: same agent allowed for tester by coordinator: the operator asked for more tests\n" +
		"TPF-5: sign-off by tester at 2026-12-12T15:00:00Z made under the same-agent allowance by coordinator: more tests after the lift\n"
	if stderr != want {
		t.Errorf("allowance lines:\n%q\nwant:\n%q", stderr, want)
	}
}

// T-5348 (older server): the plain read is sent once more and printed as today; a second task show in the same
// process sends only the plain read.
func TestTaskShowAgainstAnOlderServerFallsBackOnce(t *testing.T) {
	withStateDir(t)
	resetBarred(t)
	plainTask := map[string]any{"uuid": "2b7d3c55-55a1-4c0e-9d0e-1f00000a5348", "key": "TPF-5", "status": "QUEUED", "role": "tester"}
	s := &showServer{older: true, task: plainTask}
	useFake(t, s.serve(t))
	stdout, stderr := s.show(t)
	if len(s.queries) != 2 || !strings.Contains(s.queries[0], "notTaken") || strings.Contains(s.queries[1], "notTaken") ||
		strings.Contains(s.queries[1], "sameAgentAllowance") {
		t.Fatalf("requests %d: want the completed read, then the plain one", len(s.queries))
	}
	if s.queries[1] != withBaseMovedBy(rearm.AgentTaskProgrammatic_Operation) {
		t.Error("the fallback is not the read task show sent before")
	}
	var read map[string]any
	if err := json.Unmarshal([]byte(stdout), &read); err != nil || read["key"] != "TPF-5" {
		t.Errorf("stdout %q (%v)", stdout, err)
	}
	if stderr != "" {
		t.Errorf("stderr %q", stderr)
	}
	s.show(t)
	if len(s.queries) != 3 || strings.Contains(s.queries[2], "notTaken") {
		t.Errorf("the second show sent %d requests in all; its read selects notTaken: %v", len(s.queries),
			len(s.queries) == 3 && strings.Contains(s.queries[2], "notTaken"))
	}
}

// The completion adds each selection once, to both task show reads, and leaves a read that has them as it is.
func TestTheShowCompletionAddsEachSelectionOnce(t *testing.T) {
	for name, op := range map[string]string{
		"one": withBaseMovedBy(rearm.AgentTaskProgrammatic_Operation), "several": withBaseMovedBy(rearm.AgentTasksByUuidProgrammatic_Operation),
	} {
		got := withSameAgent(op)
		if n := strings.Count(got, "notTaken {"); n != 1 {
			t.Errorf("%s: notTaken %d times", name, n)
		}
		if n := strings.Count(got, "sameAgentAllowance {"); n != 2 {
			t.Errorf("%s: sameAgentAllowance %d times, want the task's and the sign-offs'", name, n)
		}
		if withSameAgent(got) != got {
			t.Errorf("%s: a completed read is completed again", name)
		}
	}
}
