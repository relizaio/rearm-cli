package cmd

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	rearm "github.com/relizaio/rearm-client-go"
)

// The one second try of the client library as the commands show it: a read gets it after a brief
// server fault, a command that changes something does not, and `agent wait` switches it off. The
// requests are counted where they arrive.

const secondTryBusy = `{"message":"Service Unavailable"}`

// T-6455: one 503, then the answer: today's output, and the same request twice.
func TestAReadIsTriedTwiceAfterABriefFault(t *testing.T) {
	for _, status := range []int{500, 502, 503, 504} {
		res, reqs := delSecretsRun(t, delSecretsAnswer{status: status, body: secondTryBusy}, delSecretsOK(delSecretsAHost))
		delSecretsWant(t, res, reqs, 2, delSecretsStdoutHost, "", 0)
		if !reflect.DeepEqual(reqs[0], reqs[1]) {
			t.Errorf("%d: the second request %+v differs from the first %+v", status, reqs[1], reqs[0])
		}
	}
}

// T-6456: the fault stays: two requests, not more, and the error says so.
func TestAReadThatFailsTwiceSaysSo(t *testing.T) {
	busy := delSecretsAnswer{status: 503, body: secondTryBusy}
	res, reqs := delSecretsRun(t, busy, busy, delSecretsOK(delSecretsAHost))
	delSecretsWant(t, res, reqs, 2, "Error: rearm: request failed with status 503 (tried twice)\n", "", 1)
}

// T-6457: a mutation and an upload arrive once, whatever the server says after it.
func TestAChangeIsSentOnceAfterABriefFault(t *testing.T) {
	doc := artFile(t, t.TempDir(), "doc.json")
	cases := []struct {
		name, command, operation string
		args                     []string
		upload                   bool
	}{
		{"a mutation", "getversion", "GetNewVersionProgrammatic", []string{"--branch", "main", "--component", "c"}, false},
		{"an upload", "getversion", "GetNewVersionProgrammatic",
			[]string{"--branch", "main", "--component", "c", "--scearts", jsonArg(t, []any{art(doc, "OTHER", "d")})}, true},
	}
	for _, c := range cases {
		for _, status := range []int{500, 502, 503, 504} {
			f := newFakeServer(t, func(n int, r recordedRequest) (int, string) {
				if n == 0 {
					return status, secondTryBusy
				}
				return 200, dataBody(map[string]any{rootFieldOf(r.Query): map[string]any{"version": "1.0.0"}})
			})
			res := runImportChild(t, f.srv.URL, c.command, c.args, childOpts{simulated: true})
			reqs, _ := f.recorded()
			if len(reqs) != 1 || reqs[0].OperationName != c.operation || (len(reqs[0].Files) == 1) != c.upload {
				t.Fatalf("%s, %d: want one %s, got %+v", c.name, status, c.operation, reqs)
			}
			want := fmt.Sprintf("Error: rearm: request failed with status %d\n", status)
			if res.exit != 1 || res.stderr != "" || res.stdout != want {
				t.Errorf("%s, %d: want exit 1 and %q, got\n%s", c.name, status, want, res)
			}
		}
	}
}

// T-6458: `agent wait` asks again at its next interval, so each of its requests is sent once: the
// poll, the lookup of a board's name before it, and the token request.
func TestAgentWaitMakesNoSecondTry(t *testing.T) {
	const session = "11111111-2222-3333-4444-555555555555"
	const token = `{"access_token":"t-1","token_type":"Bearer","expires_in":3600}`
	wait := []string{"agent", "wait", "--session", session, "--max-failures", "1"}
	cases := []struct {
		name    string
		args    []string
		good    int // requests answered well before the fault: the token request, or none
		graphql int
	}{
		{"the poll", wait, 1, 1},
		{"the lookup of the board", append(append([]string{}, wait...), "--board", "a-board"), 1, 1},
		{"the token request", wait, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeServer(t, func(n int, r recordedRequest) (int, string) {
				if n < c.good {
					return 200, token
				}
				return 503, secondTryBusy
			})
			res := runCompressionChild(t, f.srv.URL, c.args)
			reqs, _ := f.recorded()
			graphql := 0
			for _, r := range reqs {
				if r.Query != "" {
					graphql++
				}
			}
			if len(reqs) != 1+c.graphql || graphql != c.graphql {
				t.Errorf("want one token request and %d GraphQL requests, got %+v", c.graphql, reqs)
			}
			if res.exit != 1 || res.stdout != "" || !strings.Contains(res.stderr, "status 503") || strings.Contains(res.stderr, "tried twice") {
				t.Errorf("want exit 1 and the status without a note, got\n%s", res)
			}
		})
	}
}

// The operations T-6457 sends change something; a query under these names would be tried twice.
func TestTheChangesOfTheSecondTryTestsAreMutations(t *testing.T) {
	if !strings.HasPrefix(strings.TrimSpace(rearm.GetNewVersionProgrammatic_Operation), "mutation") {
		t.Error("GetNewVersionProgrammatic is not a mutation")
	}
}
