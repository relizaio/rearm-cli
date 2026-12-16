package cmd

import (
	"errors"
	"testing"
	"time"
)

// F-1 of the tester's round 1 (task TPF-392, design TPF-390 3.4 and 3.11): a server older than the barred notice
// answers the notice query with the programmatic endpoint's refusal, not with a FieldUndefined error. Both switch
// the notice off for the process, silently.

const programmaticRefusalText = "rearm: Not available on the programmatic endpoint: agentTasksBarredProgrammatic. " +
	"These operations are for signed-in users; use /graphql with a user session."

func TestAnOlderServersAnswerToTheNoticeIsRecognised(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"field undefined": {errors.New("Validation error (FieldUndefined@[agentTasksBarredProgrammatic]) : Field 'agentTasksBarredProgrammatic' in type 'Query' is undefined"), true},
		"programmatic refusal as a real older server sends it": {errors.New(programmaticRefusalText), true},
		"refusal of another field":                             {errors.New("rearm: Not available on the programmatic endpoint: someOtherQuery. These operations are for signed-in users"), false},
		"undefined other field":                                {errors.New("Field 'someOtherQuery' in type 'Query' is undefined"), false},
		"transport":                                            {errors.New("dial tcp: connection refused"), false},
	} {
		if got := barredQueryUnknown(c.err); got != c.want {
			t.Errorf("%s: barredQueryUnknown = %v, want %v", name, got, c.want)
		}
	}
}

// A wait against an older server's real answer prints nothing about the notice and asks it once.
func TestAWaitOnAnOlderServerIsSilentAboutTheNotice(t *testing.T) {
	withStateDir(t)
	resetBarred(t)
	clk := start()
	o, err := barredWorker(t, 30, 20*time.Minute).failingAfter(1)
	if err != nil {
		t.Fatal(err)
	}
	e := errors.New(programmaticRefusalText)
	b := &barredAnswers{clk: clk, errs: []error{e, e, e, e, e, e}}
	code, _, stderr := runBarred(t, o, barredBoard{&fakeBoard{offers: []interface{}{nil}}, b}, clk)
	if code != waitExitTimeout {
		t.Errorf("exit %d, want the timeout", code)
	}
	if lines := barredLines(stderr); len(lines) != 0 {
		t.Errorf("stderr %q, want no line about the notice", lines)
	}
	if len(b.at) != 1 || !barredQueryOff {
		t.Errorf("asked %d times, switch %v: want once and switched off", len(b.at), barredQueryOff)
	}
}
