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
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// What the coordinator changes on a task that waits, without authorizing it again: the model strength it requires
// (raise only) and the tasks it depends on. Both mutations are local to the CLI, as the commission is, so the verbs
// need no rearm-client-go pin move.

const raiseStrengthOperation = `mutation AgentTaskRaiseStrengthProgrammatic ($taskUuid: ID!, $sessionUuid: ID!, $requiredStrength: Float!) {
	agentTaskRaiseStrengthProgrammatic(taskUuid: $taskUuid, sessionUuid: $sessionUuid, requiredStrength: $requiredStrength) {
	key number uuid org board title status role requiredStrength hold { kind level reason }
} }`

const changeDependenciesOperation = `mutation AgentTaskChangeDependenciesProgrammatic ($taskUuid: ID!, $sessionUuid: ID!, $add: [ID!], $remove: [ID!]) {
	agentTaskChangeDependenciesProgrammatic(taskUuid: $taskUuid, sessionUuid: $sessionUuid, add: $add, remove: $remove) {
	key number uuid org board title status role dependsOn hold { kind level reason }
} }`

var (
	raiseStrengthRequired string
	dependsAdd            []string
	dependsRemove         []string
)

var agentTaskStrengthCmd = &cobra.Command{
	Use:   "strength <task>",
	Short: "Coordinator: raise the model strength a QUEUED or ON_HOLD task requires (--required)",
	Long: `Raises the model strength a waiting task requires, without authorizing it again. Raise only: the server refuses a
value below what the task needs in its role now. Each role needs the higher of the task's strength and its own, so a
raise never weakens a later role. To lower or clear one, ask the operator ('rearm boards strength').`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		required, err := parseRequiredStrength(raiseStrengthRequired)
		if err != nil {
			fail(strings.Replace(err.Error(), "--required-strength", "--required", 1))
		}
		task := runGqlReadCompact(raiseStrengthOperation, map[string]interface{}{
			"taskUuid": args[0], "sessionUuid": taskSessionUuid, "requiredStrength": required,
		}, "agentTaskRaiseStrengthProgrammatic")
		printChanged(task, "requiredStrength", "requires model strength")
	},
}

var agentTaskDependsCmd = &cobra.Command{
	Use:   "depends <task>",
	Short: "Coordinator: add and remove dependencies of a task nobody is working (--add, --remove)",
	Long: `Changes what a PENDING_INTAKE, QUEUED, AWAITING_COORDINATOR or ON_HOLD task depends on, without authorizing it again.
A QUEUED task waits until every dependency is COMPLETED and then starts by itself: it needs no hold. For the others the
board posts an ALERT when the last dependency completes, and for all of them when one is cancelled, which wakes
'rearm agent wait --coordinator'.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		vars, err := dependsVariables(args[0], taskSessionUuid, dependsAdd, dependsRemove)
		if err != nil {
			fail(err.Error())
		}
		printChanged(runGqlReadCompact(changeDependenciesOperation, vars, "agentTaskChangeDependenciesProgrammatic"),
			"dependsOn", "depends on")
	},
}

// printChanged adds the changed value to the compact lines, which do not carry it; --json prints it already.
func printChanged(task interface{}, field, label string) {
	if t, _ := task.(map[string]interface{}); t != nil && !compactJson {
		fmt.Println(label + " " + changedValue(t[field]))
	}
}

func changedValue(v interface{}) string {
	list, isList := v.([]interface{})
	if !isList {
		return fmt.Sprint(v)
	}
	if len(list) == 0 {
		return "no task"
	}
	var out []string
	for _, e := range list {
		out = append(out, fmt.Sprint(e))
	}
	return strings.Join(out, ", ")
}

func dependsVariables(task, session string, add, remove []string) (map[string]interface{}, error) {
	if len(add) == 0 && len(remove) == 0 {
		return nil, errors.New("give --add or --remove")
	}
	vars := map[string]interface{}{"taskUuid": task, "sessionUuid": session}
	if len(add) > 0 {
		vars["add"] = add
	}
	if len(remove) > 0 {
		vars["remove"] = remove
	}
	return vars, nil
}

func init() {
	agentTaskStrengthCmd.Flags().StringVar(&raiseStrengthRequired, "required", "", "The strength the task requires, at most two decimals (required)")
	_ = agentTaskStrengthCmd.MarkFlagRequired("required")
	agentTaskDependsCmd.Flags().StringSliceVar(&dependsAdd, "add", nil, "Task keys or uuids it depends on as well (comma-separated or repeated)")
	agentTaskDependsCmd.Flags().StringSliceVar(&dependsRemove, "remove", nil, "Task keys or uuids it no longer depends on (comma-separated or repeated)")
	acceptTaskKeys(agentTaskStrengthCmd, firstTaskArg, nil, nil)
	acceptTaskKeys(agentTaskDependsCmd, firstTaskArg, nil, []*[]string{&dependsAdd, &dependsRemove})
	for _, c := range []*cobra.Command{agentTaskStrengthCmd, agentTaskDependsCmd} {
		c.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Calling session uuid (the coordinator seat) (required)")
		_ = c.MarkPersistentFlagRequired("session")
		agentTaskCmd.AddCommand(c)
	}
}
