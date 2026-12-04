package cmd

import (
	"reflect"
	"strings"
	"testing"
)

func TestDependsSendsOnlyWhatWasGiven(t *testing.T) {
	if _, err := dependsVariables("t", "s", nil, nil); err == nil || !strings.Contains(err.Error(), "--add or --remove") {
		t.Errorf("nothing to change: %v", err)
	}
	got, err := dependsVariables("t", "s", []string{"a", "b"}, nil)
	want := map[string]interface{}{"taskUuid": "t", "sessionUuid": "s", "add": []string{"a", "b"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
}

func TestTheWaitingTaskVerbsNeedTheSeatsSession(t *testing.T) {
	for _, c := range []string{"strength", "depends"} {
		found, _, err := agentTaskCmd.Find([]string{c})
		if err != nil || found.Name() != c || found.Flag("session") == nil || found.Flag("json") == nil {
			t.Errorf("agent task %s: %v, %v", c, found, err)
		}
	}
}

func TestTheChangedValueIsPrinted(t *testing.T) {
	for want, v := range map[string]interface{}{"4.25": 4.25, "no task": []interface{}{}, "a, b": []interface{}{"a", "b"}} {
		if got := changedValue(v); got != want {
			t.Errorf("changedValue(%v) = %q, want %q", v, got, want)
		}
	}
}
