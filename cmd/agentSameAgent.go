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

package cmd

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	rearm "github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

// The same-agent rule (task TPF-392, design TPF-390 3.4, 3.5 and 3.7). A role that requires a distinct agent is
// not offered to the agent of the task's last sign-off. The server says so in three places, and the CLI carries
// each one: the barred notice after a poll that brought no offer (wait and task next), the notTaken and allowance
// lines of task show, and the coordinator seat's allow-same-agent verb. Every sentence a reader sees comes from the
// server; the CLI adds only labels.

const (
	// barredEvery is how often a worker's wait asks the notice again while it is offered nothing.
	barredEvery = 5 * time.Minute
	// barredQuery names the notice query in the server's error for a schema without it.
	barredQuery = "agentTasksBarredProgrammatic"
)

var (
	// barredQueryOff is set once the server said it does not know the notice query: it is not asked again in
	// this process, and nothing is printed about it.
	barredQueryOff bool
	// barredFailureTold is set once another failure of the notice was printed: one line per process.
	barredFailureTold bool
	// sameAgentShowOff is set once the server refused the completed task show read for a field it does not
	// know: task show sends the plain read for the rest of the process.
	sameAgentShowOff bool
	// allowSameAgentReason is the --reason of task allow-same-agent.
	allowSameAgentReason string
)

// barredReader reads the notice. cliWaitClient is one; a wait's client that is not one asks nothing.
type barredReader interface {
	barred(session, board string, roles []string) ([]map[string]interface{}, error)
}

func (cliWaitClient) barred(session, board string, roles []string) ([]map[string]interface{}, error) {
	vars := map[string]interface{}{"sessionUuid": session}
	if board != "" {
		vars["boardUuid"] = board
	}
	if len(roles) > 0 {
		vars["roles"] = roles
	}
	data, err := sendGraphQLRequest(rearm.AgentTasksBarredProgrammatic_Operation, vars)
	if err != nil {
		return nil, err
	}
	return mapsOf(data[barredQuery]), nil
}

// barredNotice is one run's notice: what the latest answer held, what this run told, and when it last asked.
type barredNotice struct {
	session string
	asked   bool
	askedAt time.Time
	// told is task uuid to the lastSignOffAt this session was told for: read from the session's state when this
	// host has one, and kept in the run in any case, so a session without state is told once per run.
	told map[string]string
	// latest is the latest answer, as served.
	latest []map[string]interface{}
	// toldInRun marks the entries (task and lastSignOffAt) whose line this run printed.
	toldInRun map[string]bool
}

func newBarredNotice(session string) *barredNotice {
	n := &barredNotice{session: session, told: map[string]string{}, toldInRun: map[string]bool{}}
	if st := findStateBySessionUuid(session); st != nil {
		for k, v := range st.BarredTold {
			n.told[k] = v
		}
	}
	return n
}

// programmaticRefusal is the sentence the programmatic endpoint of a server older than the notice answers with
// for a root field it does not serve; it comes before schema validation, so it replaces the FieldUndefined error.
const programmaticRefusal = "not available on the programmatic endpoint"

// barredQueryUnknown says whether an error is an older server's answer to the notice query: the schema's
// FieldUndefined validation error or the programmatic endpoint's refusal, either one naming the query.
func barredQueryUnknown(err error) bool {
	if !strings.Contains(err.Error(), barredQuery) {
		return false
	}
	return isFieldUndefinedError(err) || strings.Contains(strings.ToLower(err.Error()), programmaticRefusal)
}

// due says whether a wait asks at this poll: at the first poll without an offer, then at most every 5 minutes.
func (n *barredNotice) due(now time.Time) bool {
	return !barredQueryOff && (!n.asked || now.Sub(n.askedAt) >= barredEvery)
}

// read asks the notice once and tells what is new. A failure is never a failed poll: an older server's answer
// switches the notice off silently, any other failure prints one line per process.
func (n *barredNotice) read(r barredReader, board string, roles []string, now time.Time) {
	if barredQueryOff {
		return
	}
	n.asked, n.askedAt = true, now
	entries, err := r.barred(n.session, board, roles)
	if err != nil {
		if barredQueryUnknown(err) {
			barredQueryOff = true
			return
		}
		if !barredFailureTold {
			barredFailureTold = true
			fmt.Fprintf(os.Stderr, "rearm: could not read the tasks the same-agent rule keeps from this session: %v\n", err)
		}
		return
	}
	n.tell(entries)
}

// tell prints "rearm: <message>" on stderr for each entry this session was not told of (its task absent from what
// it was told, or told for another lastSignOffAt), then keeps the latest answer's tasks as told, in the run and in
// the session's state when this host has one.
func (n *barredNotice) tell(entries []map[string]interface{}) {
	next := map[string]string{}
	for _, e := range entries {
		task, at := str(e["task"]), str(e["lastSignOffAt"])
		if prev, ok := n.told[task]; !ok || prev != at {
			fmt.Fprintln(os.Stderr, "rearm: "+str(e["message"]))
			n.toldInRun[task+" "+at] = true
		}
		next[task] = at
	}
	n.latest = entries
	if sameStrings(n.told, next) {
		return
	}
	n.told = next
	st := findStateBySessionUuid(n.session)
	if st == nil {
		return
	}
	st.BarredTold = next
	if len(next) == 0 {
		st.BarredTold = nil
	}
	if err := writeAgentState(st); err != nil {
		fmt.Fprintf(os.Stderr, "rearm: could not record the barred tasks locally: %v\n", err)
	}
}

// entries is the latest answer as served, each with "new": whether this run printed its line.
func (n *barredNotice) entries() []interface{} {
	out := make([]interface{}, 0, len(n.latest))
	for _, e := range n.latest {
		m := make(map[string]interface{}, len(e)+1)
		for k, v := range e {
			m[k] = v
		}
		m["new"] = n.toldInRun[str(e["task"])+" "+str(e["lastSignOffAt"])]
		out = append(out, m)
	}
	return out
}

// addTo puts "barred" into an object a wait prints, only when the latest answer was not empty.
func (n *barredNotice) addTo(obj map[string]interface{}) {
	if n == nil || len(n.latest) == 0 {
		return
	}
	obj["barred"] = n.entries()
}

func sameStrings(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// tellBarredAfterNext is task next's notice: asked once when the poll brought no offer.
func tellBarredAfterNext(session, board string, roles []string) {
	newBarredNotice(session).read(cliWaitClient{}, board, roles, time.Now())
}

// ---------- task show ----------

const sameAgentAllowanceSelection = "sameAgentAllowance { role roleUuid agent againstSignedOffAt grantedBy { ...ActorFields } grantedAt reason }"

var (
	showSignOffsSelect      = regexp.MustCompile(`signOffs\s*\{`)
	showStatusHistorySelect = regexp.MustCompile(`statusHistory\s*\{`)
)

// withSameAgent completes a task read with notTaken, the standing allowance and each sign-off's allowance, when
// the operation does not read them already.
func withSameAgent(op string) string {
	if strings.Contains(op, "notTaken") {
		return op
	}
	op = showSignOffsSelect.ReplaceAllString(op, "signOffs { "+sameAgentAllowanceSelection)
	return showStatusHistorySelect.ReplaceAllString(op, "notTaken { reason role queuedSince barStands lastSignOffRole"+
		" lastSignOffAt alertedAt message } "+sameAgentAllowanceSelection+" statusHistory {")
}

// sameAgentUndefined says whether an error is a server's refusal of a field it does not know, naming one of the
// fields withSameAgent adds.
func sameAgentUndefined(err error) bool {
	if !isFieldUndefinedError(err) {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "notTaken") || strings.Contains(msg, "sameAgentAllowance")
}

// sendTaskShow sends the completed read; an older server's refusal of the completion sends the read as it was,
// once more, and the completion stays off for the process.
func sendTaskShow(op string, vars map[string]interface{}) (map[string]interface{}, error) {
	if !sameAgentShowOff {
		data, err := sendGraphQLRequest(withSameAgent(op), vars)
		if err == nil || !sameAgentUndefined(err) {
			return data, err
		}
		sameAgentShowOff = true
	}
	return sendGraphQLRequest(op, vars)
}

// runTaskShowRead is runGqlTasksRead through sendTaskShow.
func runTaskShowRead(op string, vars map[string]interface{}, key string) interface{} {
	data, err := sendTaskShow(op, vars)
	if err != nil {
		printRefusal(err)
		os.Exit(1)
	}
	fmt.Println(string(keyFirstJSON(data[key])))
	return data[key]
}

// printSameAgent writes, keyed by task, the notTaken message, a line for a standing allowance, and a line per
// sign-off made under one, to stderr.
func printSameAgent(read interface{}) {
	for _, t := range tasksOf(read) {
		key := orElse(str(t["key"]), str(t["uuid"]))
		for _, line := range sameAgentLines(t) {
			fmt.Fprintln(os.Stderr, key+": "+line)
		}
	}
}

// sameAgentLines are the task's lines: the server's notTaken message; "same agent allowed for <role> by <actor>:
// <reason>"; and "sign-off by <role> at <signedOffAt> made under the same-agent allowance by <actor>: <reason>".
func sameAgentLines(t map[string]interface{}) []string {
	var out []string
	if nt, _ := t["notTaken"].(map[string]interface{}); nt != nil {
		out = append(out, str(nt["message"]))
	}
	if a, _ := t["sameAgentAllowance"].(map[string]interface{}); a != nil {
		out = append(out, "same agent allowed for "+str(a["role"])+" by "+allowanceActor(a)+": "+str(a["reason"]))
	}
	for _, s := range asList(t["signOffs"]) {
		if a, _ := s["sameAgentAllowance"].(map[string]interface{}); a != nil {
			out = append(out, "sign-off by "+str(s["role"])+" at "+str(s["signedOffAt"])+
				" made under the same-agent allowance by "+allowanceActor(a)+": "+str(a["reason"]))
		}
	}
	return out
}

// allowanceActor names who granted it: the actor's name, else its kind in lower case.
func allowanceActor(a map[string]interface{}) string {
	g, _ := a["grantedBy"].(map[string]interface{})
	return orElse(str(g["name"]), strings.ToLower(str(g["kind"])))
}

// ---------- task allow-same-agent ----------

var agentTaskAllowSameAgentCmd = &cobra.Command{
	Use:   "allow-same-agent <task-uuid>",
	Short: "Coordinator: allow the agent of the last sign-off to take the queued task's role again (same-agent rule)",
	Long: `A role that requires a distinct agent is not offered to the agent that made the task's last sign-off. When
the task is sent back to that role for more of the same work and no seat of another agent can take it, the
coordinator seat allows that agent once, with a reason: the allowance is for this task, its current role, that
agent and that sign-off, and ends with the next sign-off on the task. It is recorded on the task's history
(ALLOW_SAME_AGENT), posted as an INFO, and copied onto the sign-off made under it.

Only on a QUEUED task. The seat is refused when it runs under the same agent, or the same agent identity, as the
agent it would allow; a person with write access to the board can allow it on the task page instead. task show
says why a queued task is not being taken.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGqlCompact(rearm.AgentTaskAllowSameAgentProgrammatic_Operation,
			allowSameAgentVariables(args[0], taskSessionUuid, allowSameAgentReason), "agentTaskAllowSameAgentProgrammatic")
	},
}

// allowSameAgentVariables is the mutation's input: the task, the seat's session and the reason.
func allowSameAgentVariables(task, session, reason string) map[string]interface{} {
	return map[string]interface{}{"taskUuid": task, "sessionUuid": session, "reason": reason}
}

func init() {
	agentTaskAllowSameAgentCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Coordinator seat session uuid (required)")
	agentTaskAllowSameAgentCmd.PersistentFlags().StringVar(&allowSameAgentReason, "reason", "", "Why the same agent may take the role again (required)")
	_ = agentTaskAllowSameAgentCmd.MarkPersistentFlagRequired("session")
	_ = agentTaskAllowSameAgentCmd.MarkPersistentFlagRequired("reason")
	acceptTaskKeys(agentTaskAllowSameAgentCmd, firstTaskArg, nil, nil)
	agentTaskCmd.AddCommand(agentTaskAllowSameAgentCmd)
}
