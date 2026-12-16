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
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/relizaio/rearm-client-go"
	"github.com/spf13/cobra"
)

// Agent task boards: hub-and-spoke task distribution over an external
// tracker. The board's coordinator (singleton, session-bound seat)
// authorizes and orders tasks; workers pull role-lessly and every
// sign-off or return redirects the task back to the coordinator. The
// authoritative design doc is served by the backend team; the runtime
// contract for agents is $REARM_URL/api/agents/orientation.md.
//
//   rearm agent board list | show <board>
//   rearm agent board coordinate <board> --session <uuid>
//   rearm agent board pause|resume <board> --session <uuid> [--reason r]
//   rearm agent board roleconfig set <board> --session <uuid> --name <r> [--run-when-tagged-any <keys>] [--run-when-tagged-none <keys>] [--run-when-clear] [...]
//   rearm agent board roleconfig list <board>
//   rearm agent task register --board <uuid> --external-ref <ref> --title <t> [--session <uuid>]
//   rearm agent task next --session <uuid> [--board <uuid>]
//   rearm agent task assign <task-uuid> --session <uuid>
//   rearm agent task signoff <task-uuid> --session <uuid> --outcome PASSED|REJECTED [--note n] [--no-change] [--no-split] [--pr <url>]...
//   rearm agent task return <task-uuid> --session <uuid> --reason <enum> [--description d]
//   rearm agent task authorize <task-uuid> --session <uuid> --role <r> [--order N]
//   rearm agent task confirm-answer <task-uuid> --session <uuid> --verdict CONFIRMED|REFUSED [--note n]
//   rearm agent task order <task-uuid> --session <uuid> --order N
//   rearm agent task split <task-uuid> --session <uuid> --children-json '[{"title":"..."}]'
//   rearm agent task complete|cancel <task-uuid> --session <uuid> [--note n]
//   rearm agent task bindref <task-uuid> --external-ref <ref> [--source-url u]
//   rearm agent task linkpr <task-uuid> --pr-url <u>
//   rearm agent task show <task-uuid> [--session s] | list --board <uuid> [--status S]

var (
	taskBoardUuid    string
	taskExternalRef  string
	taskTitle        string
	taskDescription  string
	taskLevel        int
	taskLevelSet     bool
	taskLevelClear   bool
	taskSourceUrl    string
	taskSessionUuid  string
	taskRole         string
	taskReopenReason string
	taskOrder        int
	taskOutcome      string
	taskNote         string
	taskReturnReason string
	taskReturnDesc   string
	taskChildrenJson string
	taskPrUrl        string
	taskOutputs      []string
	// Task documents read by other means, added to what show and assign recorded (RD2-34).
	taskSeen []string
	// The pass's round changes nothing to build (RD4-13): after a review item about the signing role's own
	// document, the task goes back to the filer instead of to the role that builds from the round; after a
	// question, it stops at the coordinator for confirmation (TPF-171).
	taskNoChange bool
	// The design fits one coder pass (TPF-152 W1): a waiver of the coordinator's design checkpoint, per design round.
	taskNoSplit      bool
	taskShowSession  string
	taskRoles        []string
	taskStrength     string
	taskBudget       string
	taskStatusFilter string
	taskChangedSince string
	taskPauseReason  string
	taskDependsOn    []string
	taskEventKind    string
	roleName         string
	rolePrompt       string
	rolePromptFile   string
	roleOrder        int
	roleWipLimit     int
	roleDistinct     bool
	roleInactive     bool
	roleCheckpoint   bool
	roleRunWhenAny   []string
	roleRunWhenNone  []string
	roleRunWhenClear bool
)

func runGql(query string, variables map[string]interface{}, key string) {
	runGqlRead(query, variables, key)
}

// runGqlRead is runGql that also hands back what it printed, for a command that records part of it.
func runGqlRead(query string, variables map[string]interface{}, key string) interface{} {
	data, err := sendGraphQLRequest(query, variables)
	if err != nil {
		printRefusal(err)
		os.Exit(1)
	}
	emitJson(data[key])
	return data[key]
}

// ---------- board ----------

var agentBoardCmd = &cobra.Command{
	Use:   "board",
	Short: "Agent task boards (list / show / coordinate / pause / roleconfig)",
}

var agentBoardListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the org's boards",
	Run: func(cmd *cobra.Command, args []string) {
		runGql(rearm.AgentBoardsProgrammatic_Operation, map[string]interface{}{}, "agentBoardsProgrammatic")
	},
}

var agentBoardShowCmd = &cobra.Command{
	Use:   "show <board>",
	Short: "Show one board incl. sources, pause state, seat, coordinator prompt, document components and documents root",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGql(rearm.AgentBoardProgrammatic_Operation, map[string]interface{}{"boardUuid": boardArg(args[0])}, "agentBoardProgrammatic")
	},
}

var agentBoardSnapshotCmd = &cobra.Command{
	Use:   "snapshot <board>",
	Short: "Every task on the board: who holds it, what it waits on, its documents and questions",
	Long: `Returns the whole board in one call: each task with its holder, its
dependencies WITH their statuses, the newest release of each document type,
and the question it is waiting on if any.

Use this instead of listing tasks and then asking about each one. Nothing in
progress appears here -- a hop has no outputs until it signs off -- so what you
see is what has actually been published.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGql(rearm.AgentBoardSnapshotProgrammatic_Operation,
			map[string]interface{}{"boardUuid": boardArg(args[0])}, "agentBoardSnapshotProgrammatic")
	},
}

var agentBoardCoordinateCmd = &cobra.Command{
	Use:   "coordinate <board>",
	Short: "Claim the board's singleton coordinator seat for the calling session",
	Long: `Claims the coordinator seat. The seat is held until the session closes
and the seat session can take no task assignments. Returns the board
including servedCoordinatorPrompt - assume it: the board's coordinatorPrompt,
then who merges on this board and how (delivery.merge). Its version is
coordinatorPromptByVersion.version; a later claim from the same context
passes it with --prompt-version and, when unchanged, the board carries
coordinatorPromptByVersion {version, status: UNCHANGED} and no
servedCoordinatorPrompt; the stored coordinatorPrompt is no longer printed.
A claim from a new context passes nothing and gets the text. --full-prompt
as for task next.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		requirePromptFlags(coordinatePromptFlags)
		board := boardArg(args[0])
		variables := map[string]interface{}{"boardUuid": board, "sessionUuid": taskSessionUuid}
		held, send := heldVersionsToSend(coordinatePromptFlags)
		if send {
			variables["heldVersions"] = held
		}
		data, legacy, err := sendByVersion(rearm.AgentBoardCoordinateByPromptVersion_Operation,
			rearm.AgentBoardCoordinateProgrammatic_Operation, variables)
		if err != nil {
			printRefusal(err)
			os.Exit(1)
		}
		claimed := data["agentBoardCoordinateProgrammatic"]
		version, status := "", ""
		if m, ok := claimed.(map[string]interface{}); ok && !legacy {
			version, status, _ = shapePromptByVersion(m, "coordinatorPromptByVersion", "servedCoordinatorPrompt")
		}
		emitJson(claimed)
		reportPromptStatus(version, status, held, send)
		// Recorded so a component-scoped `doc publish`, which names no task, can still tell which
		// board it belongs to. Only the seat gives a session a board without a task.
		rememberBoard(taskSessionUuid, board)
	},
}

func boardPauseRun(pause bool) func(cmd *cobra.Command, args []string) {
	return func(cmd *cobra.Command, args []string) {
		variables := map[string]interface{}{"boardUuid": boardArg(args[0]), "sessionUuid": taskSessionUuid, "pause": pause}
		if taskPauseReason != "" {
			variables["reason"] = taskPauseReason
		}
		runGql(rearm.AgentBoardCoordinatorPauseProgrammatic_Operation, variables, "agentBoardCoordinatorPauseProgrammatic")
	}
}

var agentBoardPauseCmd = &cobra.Command{
	Use:   "pause <board>",
	Short: "Coordinator pause: stop new assignments (cannot touch an OPERATOR pause)",
	Args:  cobra.ExactArgs(1),
	Run:   boardPauseRun(true),
}

var agentBoardResumeCmd = &cobra.Command{
	Use:   "resume <board>",
	Short: "Resume the board: lift a coordinator pause",
	Args:  cobra.ExactArgs(1),
	Run:   boardPauseRun(false),
}

var agentBoardPosteventCmd = &cobra.Command{
	Use:   "postevent <board>",
	Short: "Coordinator: post an ALERT or INFO notice to the board's event feed",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGql(rearm.AgentBoardPostEventProgrammatic_Operation, map[string]interface{}{"boardUuid": boardArg(args[0]), "sessionUuid": taskSessionUuid, "kind": taskEventKind, "message": taskNote}, "agentBoardPostEventProgrammatic")
	},
}

var agentBoardRoleconfigCmd = &cobra.Command{
	Use:   "roleconfig",
	Short: "Board role configuration (the coordinator role is implicit, never listed)",
}

var agentBoardRoleconfigSetCmd = &cobra.Command{
	Use:   "set <board>",
	Short: "Upsert a role config (coordinator seat required); --prompt-file wins over --prompt",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		prompt := rolePrompt
		if rolePromptFile != "" {
			b, err := os.ReadFile(rolePromptFile)
			if err != nil {
				printRefusal(err)
				os.Exit(1)
			}
			prompt = string(b)
		}
		if cmd.Flags().Changed("run-when-clear") && roleRunWhenClear &&
			(cmd.Flags().Changed("run-when-tagged-any") || cmd.Flags().Changed("run-when-tagged-none")) {
			printRefusal(errors.New(runWhenClearAlone))
			os.Exit(1)
		}
		input := roleconfigSetInput(cmd, prompt)
		runGql(rearm.AgentTaskRoleConfigSetProgrammatic_Operation, map[string]interface{}{"boardUuid": boardArg(args[0]), "sessionUuid": taskSessionUuid, "input": input}, "agentTaskRoleConfigSetProgrammatic")
	},
}

// roleconfigSetInput is the role config input roleconfig set sends. Every field goes only when its flag was given;
// the server reads an absent field as "leave it", so a set that names one field changes only that field
// (--order 0 and --inactive=false are given, and sent). --coordinator-checkpoint=false sends false (task SPLIT-7).
// runWhen (task TPF-156): the two lists go together as the whole condition, a list left out sent empty;
// --run-when-clear sends null, which clears it.
func roleconfigSetInput(cmd *cobra.Command, prompt string) map[string]interface{} {
	input := map[string]interface{}{"name": roleName}
	if cmd.Flags().Changed("order") {
		input["orderIndex"] = roleOrder
	}
	if cmd.Flags().Changed("require-distinct-agent") {
		input["requireDistinctAgent"] = roleDistinct
	}
	if cmd.Flags().Changed("inactive") {
		input["active"] = !roleInactive
	}
	if prompt != "" {
		input["prompt"] = prompt
	}
	if roleWipLimit > 0 {
		input["wipLimit"] = roleWipLimit
	}
	if cmd.Flags().Changed("coordinator-checkpoint") {
		input["coordinatorCheckpoint"] = roleCheckpoint
	}
	if cmd.Flags().Changed("run-when-clear") && roleRunWhenClear {
		input["runWhen"] = nil
	} else if cmd.Flags().Changed("run-when-tagged-any") || cmd.Flags().Changed("run-when-tagged-none") {
		input["runWhen"] = map[string]interface{}{"taggedAny": keys(roleRunWhenAny), "taggedNone": keys(roleRunWhenNone)}
	}
	return input
}

var agentBoardRoleconfigListCmd = &cobra.Command{
	Use:   "list <board>",
	Short: "List a board's role configs in order; a role's runWhen condition is printed on stderr",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		read := runGqlRead(rearm.AgentTaskRoleConfigsProgrammatic_Operation, map[string]interface{}{"boardUuid": boardArg(args[0])}, "agentTaskRoleConfigsProgrammatic")
		printRunWhenLines(read)
	},
}

// ---------- task ----------

var agentTaskCmd = &cobra.Command{
	Use:   "task",
	Short: "Agent tasks on a board (register / next / assign / signoff / return / hub ops)",
	Long: `Hub-and-spoke task lifecycle: the coordinator authorizes and orders
tasks, workers pull role-lessly (the server answers with the role to
assume and its served prompt), and every sign-off or return redirects
the task back to the coordinator.

A task argument, and --task, --depends-on and --parent, take the task's uuid
or its key, e.g. RD-42: the key is resolved to the uuid before the call.`,
}

var agentTaskRegisterCmd = &cobra.Command{
	Use:   "register",
	Short: "Register a tracker item as a PENDING_INTAKE task (idempotent; source-validated)",
	Long: `Registers a tracker item as a PENDING_INTAKE task.

The title is one line of at most 120 characters -- what a card shows; the
server refuses a longer one or one with a line break. Everything else goes in
--description (at most 4000 characters, kept whole).`,
	Run: func(cmd *cobra.Command, args []string) {
		taskLevelSet = cmd.Flags().Changed("work-level")
		if taskBoardUuid != "" {
			taskBoardUuid = boardArg(taskBoardUuid)
		}
		runGqlCompact(rearm.AgentTaskRegisterProgrammatic_Operation, map[string]interface{}{"input": agentRegisterInput()},
			"agentTaskRegisterProgrammatic")
	},
}

// agentRegisterInput is the agent's register input from the flags: the description goes with the
// title when one was given (task fceb1e57).
func agentRegisterInput() map[string]interface{} {
	input := map[string]interface{}{"boardUuid": taskBoardUuid, "title": taskTitle}
	if taskDescription != "" {
		input["description"] = taskDescription
	}
	if taskExternalRef != "" {
		input["externalRef"] = taskExternalRef
	}
	if taskSourceUrl != "" {
		input["sourceUrl"] = taskSourceUrl
	}
	if taskSessionUuid != "" {
		input["sessionUuid"] = taskSessionUuid
	}
	if taskLevelSet {
		input["workLevel"] = taskLevel
	}
	return withGroupAndTags(input, taskGroupKey, taskTagKeys)
}

var agentTaskNextCmd = &cobra.Command{
	Use:   "next",
	Short: "Worker poll: lowest-ordered claimable task with role + served prompt, or null",
	Long: `Asks for the next task this session may take.

--role declares the roles this agent can take -- a role name on the board
(any case) or a role uuid; repeat it or separate with commas. Only tasks
for those roles are offered, and nothing when none match or none is open.
Without --role every role is considered. The declaration is remembered
for this session, so a following 'task assign' passes the same roles.

With no offer, a queued task the same-agent rule keeps from this session (its agent made the
task's last sign-off and the role requires a distinct agent) prints one line on stderr, once;
stdout stays null.

` + promptByVersionHelp,
	Run: func(cmd *cobra.Command, args []string) {
		requirePromptFlags(nextPromptFlags)
		variables := map[string]interface{}{"sessionUuid": taskSessionUuid}
		if taskBoardUuid != "" {
			variables["boardUuid"] = boardArg(taskBoardUuid)
		}
		roles := requireRolesIfGiven(cmd)
		if len(roles) > 0 {
			variables["roles"] = roles
		}
		offered, err := nextOffer(variables, nextPromptFlags)
		if err != nil {
			printRefusal(err)
			os.Exit(1)
		}
		// Remembered only once the server has answered, and cleared by an undeclared poll, so
		// assign never carries a declaration the agent has since dropped.
		setDeclaredRoles(taskSessionUuid, roles)
		if offered == nil && len(roles) > 0 {
			fmt.Fprintf(os.Stderr, "rearm: no open task for roles %s (names are per board; "+
				"'rearm agent board roleconfig list' shows them)\n", strings.Join(roles, ", "))
		}
		if offered == nil {
			// A queued task the same-agent rule keeps from this session is told once (task TPF-392).
			board, _ := variables["boardUuid"].(string)
			tellBarredAfterNext(taskSessionUuid, board, roles)
		}
		emitJson(offered)
	},
}

// parseRequiredStrength reads --required-strength as a number. The coordinator can only raise a
// requirement, so there is no way to clear one here. Precision and the raise-only rule are the
// server's to enforce, so their refusals arrive with the server's message.
// parseBudgetUSD reads --budget: dollars, as typed, into the USD micros the server stores. Refuses
// anything that is not a non-negative amount with at most six decimals (a micro is the unit).
func parseBudgetUSD(v string) (int64, error) {
	s := strings.TrimPrefix(strings.TrimSpace(v), "$")
	if s == "" {
		return 0, fmt.Errorf("--budget must be an amount in dollars, got %q", v)
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if hasFrac && (frac == "" || len(frac) > 6) {
		return 0, fmt.Errorf("--budget must have between one and six decimals, got %q", v)
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w < 0 {
		return 0, fmt.Errorf("--budget must be a non-negative amount in dollars, got %q", v)
	}
	micros := w * 1_000_000
	if hasFrac {
		f, err := strconv.ParseInt((frac + "000000")[:6], 10, 64)
		if err != nil || strings.HasPrefix(frac, "-") || strings.HasPrefix(frac, "+") {
			return 0, fmt.Errorf("--budget must be a non-negative amount in dollars, got %q", v)
		}
		micros += f
	}
	return micros, nil
}

func parseRequiredStrength(v string) (float64, error) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return 0, fmt.Errorf("--required-strength must be a number, got %q", v)
	}
	return f, nil
}

// requireRolesIfGiven returns the declared roles, refusing a --role that was passed but is empty.
// `--role "$ROLE"` with ROLE unset would otherwise read as no declaration at all, and an agent
// that meant to restrict itself would be offered every role.
func requireRolesIfGiven(cmd *cobra.Command) []string {
	roles := cleanRoles(taskRoles)
	if cmd.Flags().Changed("role") && len(roles) == 0 {
		fmt.Fprintln(os.Stderr, "rearm: --role was given but is empty; name a role, or leave --role out to consider every role")
		os.Exit(1)
	}
	return roles
}

// cleanRoles trims the declared roles and drops blanks.
func cleanRoles(in []string) []string {
	var out []string
	for _, r := range in {
		if t := strings.TrimSpace(r); t != "" {
			out = append(out, t)
		}
	}
	return out
}

var agentTaskAssignCmd = &cobra.Command{
	Use:   "assign <task-uuid>",
	Short: "Bind the task to the calling session (QUEUED -> ASSIGNED; constraints re-checked atomically)",
	Long: `Binds the task to the calling session. The compact line ends with 'prompt unchanged (served version <v>)'
when --prompt-version named the served prompt, and with 'served prompt changed: re-read it with task brief'
when --prompt-version was given and did not; without the flag the compact lines are as before (they never
printed the text).`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		requirePromptFlags(assignPromptFlags)
		variables := map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid}
		// An explicit --role wins; otherwise the roles the last 'task next' declared, so a STRICT
		// board ranks this agent only against work it could be offered.
		roles := requireRolesIfGiven(cmd)
		if len(roles) == 0 {
			roles = declaredRoles(taskSessionUuid)
		}
		if len(roles) > 0 {
			variables["roles"] = roles
		}
		held, send := heldVersionsToSend(assignPromptFlags)
		if send {
			variables["heldVersions"] = held
		}
		data, legacy, err := sendByVersion(rearm.AgentTaskAssignByPromptVersion_Operation, rearm.AgentTaskAssignProgrammatic_Operation, variables)
		if err != nil {
			printRefusal(err)
			os.Exit(1)
		}
		assigned := data["agentTaskAssignProgrammatic"]
		if m, ok := assigned.(map[string]interface{}); ok && !legacy {
			version, status, _ := shapePromptByVersion(m, "promptByVersion", "rolePrompt")
			unchangedNotAsked(version, status, held, send)
		}
		assignSentHeldVersions = send
		printCompact(assigned)
		assignSentHeldVersions = false
		// The assign prints the task's documents: they are what the hop starts from, recorded as read (RD2-34).
		rememberSeenFromRead(taskSessionUuid, assigned)
		// Record the assignment locally so the usage hooks attribute this session's spend to it
		// without the agent having to pass --task on every turn. Runs only after the server
		// accepted the assignment, so the local file never claims a task the session does not hold.
		setCurrentTask(taskSessionUuid, args[0])
		// A new hop starts with no outputs (task RD4-7): nothing an earlier hop published on this task
		// may ride along on this hop's sign-off.
		startHopOutputs(taskSessionUuid, args[0], assignedAtOf(assigned))
	},
}

var agentTaskSignoffCmd = &cobra.Command{
	Use:   "signoff <task-uuid>",
	Short: "Record the hop's sign-off (PASSED/REJECTED); the task redirects to the coordinator",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		// The two --no-split refusals the command line alone can tell (task TPF-153), in the server's words,
		// before any link or request. The rest need the task and are the server's.
		if taskNoSplit {
			if taskOutcome != "PASSED" {
				printRefusal(errors.New(noSplitNeedsPassed))
				os.Exit(1)
			}
			if strings.TrimSpace(taskNote) == "" {
				printRefusal(errors.New(noSplitNeedsNote))
				os.Exit(1)
			}
		}
		// --pr links come first (task RD5-5): a refused link stops here, before anything is signed off.
		linked, err := linkSignOffPrs(args[0], taskSignoffPrs)
		if err != nil {
			printRefusal(err)
			os.Exit(1)
		}
		variables := map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid, "outcome": taskOutcome}
		if taskNote != "" {
			variables["note"] = taskNote
		}
		// Documents published during this hop. Sent from local state when the flag is absent, so
		// the ordinary flow is publish then sign off with no uuids copied by hand.
		if outputs := resolveOutputs(taskSessionUuid, args[0]); len(outputs) > 0 {
			variables["outputs"] = outputs
		}
		// What the hop read of the task's documents (RD2-34): the server refuses a sign-off that does not
		// acknowledge one published since the assignment. Kept until the sign-off is accepted, so a refusal
		// followed by `task show --session` sends the fuller set. Always sent, an empty list without local
		// state (RD3-14): the CLI never asks the server to skip the check.
		variables["seenInputs"] = seenInputsFor(taskSessionUuid, args[0], taskSeen)
		// Sent only when said (RD4-13); left out, it goes as null and the sign-off records nothing.
		if taskNoChange {
			variables["noChange"] = true
		}
		// Sent only when said (RD4-2): a round that changed no code passes the head check for registered PRs.
		if taskNoCode {
			variables["noCode"] = true
		}
		// Sent only when said (TPF-152 W1): left out, it goes as null and the sign-off records no waiver.
		if taskNoSplit {
			variables["noSplit"] = true
		}
		printSignOff(runHop(signOffOperation(), variables, "agentTaskSignOffProgrammatic", taskSessionUuid, args[0]), linked)
		forgetSeen(taskSessionUuid, args[0])
		forgetHopOutputs(taskSessionUuid, args[0])
		// The hop is closed; usage after this point is not this task's.
		clearCurrentTask(taskSessionUuid, args[0])
	},
}

var agentTaskReturnCmd = &cobra.Command{
	Use:   "return <task-uuid>",
	Short: "Hand the task back to the coordinator with a reason",
	Long:  `Reasons: TASK_UNCLEAR | ROLE_MISMATCH | MISSING_CAPABILITY | BLOCKED_ON_DEPENDENCY | NEEDS_HUMAN | SPLIT | OTHER. OTHER requires --description. SPLIT (requires --description, one line why; --children-json proposes the children; a proposed child may carry designFromParent: true as a suggestion that the parent's reviewed design covers it, and the seat decides) asks the coordinator to split the task: it splits it with task split --from-request or sends it on with task authorize --note, which task brief prints on your next hop.`,
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		variables := map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid, "reason": taskReturnReason}
		if taskReturnDesc != "" {
			variables["description"] = taskReturnDesc
		}
		if err := addProposedChildren(variables, taskReturnChildrenJson, cmd.Flags().Changed("children-json")); err != nil {
			printRefusal(err)
			os.Exit(1)
		}
		// Nothing is required of a return, but partial findings from an aborted hop are worth far
		// more to the next agent than a free-text reason.
		if outputs := resolveOutputs(taskSessionUuid, args[0]); len(outputs) > 0 {
			variables["outputs"] = outputs
		}
		runHopCompact(rearm.AgentTaskReturnProgrammatic_Operation, variables, "agentTaskReturnProgrammatic", taskSessionUuid, args[0])
		forgetHopOutputs(taskSessionUuid, args[0])
		clearCurrentTask(taskSessionUuid, args[0])
	},
}

var agentTaskAuthorizeCmd = &cobra.Command{
	Use:   "authorize <task-uuid>",
	Short: "Coordinator: authorize the task for a role with priority order and optional dependencies (-> QUEUED)",
	Long: `Queues the task for a role. --depends-on (comma-separated task uuids)
replaces the dependency list: the task stays queued but ineligible for
assignment until every dependency is COMPLETED - lay out the whole
plan up front and the server releases work as dependencies land.

--required-strength raises the model strength this task needs above what
its role usually asks, for work harder than the role usually is: a number
with at most two decimals. Raise only -- the server refuses a value below
the task's current requirement (its own, else the role's floor). To lower
or clear one, ask the operator. Left out, the requirement is unchanged.

--budget seeds what the task may spend, in dollars (for example 2.50). Seed
only: the server refuses it when the task already has a budget -- changing
one is the operator's decision. Left out, the budget is unchanged.

--work-level sets the task's work level, a rung of the board's ladder (0 is a
level): on a board with a ladder, set it here rather than leave the task to the
default. The server refuses a work level off the ladder, naming it, and any
work level on a board without one. Left out, the work level is unchanged.

At the design checkpoint (a task AWAITING_COORDINATOR whose designCheckpoint is
PENDING) this is how the coordinator sends the task on: --role names the
checkpoint role (usually coder) or a later one, and the record is settled
SENT_ON in the seat's name. Authorizing a design role instead keeps the record
PENDING and the task comes back to the checkpoint on its next pass.

A split request (a task AWAITING_COORDINATOR whose splitRequest.state is
REQUESTED: a role returned it with --reason SPLIT) is declined by this verb:
--role sends the task on and --note says why; the requester reads the note in
task brief. To accept the request instead, run task split <key> --from-request.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		variables := map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid, "role": taskRole}
		agentAuthorizeWorkLevel(variables, taskLevel, cmd.Flags().Changed("work-level"))
		if taskOrder != 0 {
			variables["orderIndex"] = taskOrder
		}
		if len(taskDependsOn) > 0 {
			variables["dependsOn"] = taskDependsOn
		}
		if cmd.Flags().Changed("required-strength") {
			strength, err := parseRequiredStrength(taskStrength)
			if err != nil {
				fmt.Fprintln(os.Stderr, "rearm:", err)
				os.Exit(1)
			}
			variables["requiredStrength"] = strength
		}
		if cmd.Flags().Changed("budget") {
			micros, err := parseBudgetUSD(taskBudget)
			if err != nil {
				fmt.Fprintln(os.Stderr, "rearm:", err)
				os.Exit(1)
			}
			variables["budgetMicros"] = micros
		}
		addAuthorizeNote(variables, taskNote)
		runGqlCompact(rearm.AgentTaskAuthorizeProgrammatic_Operation, variables, "agentTaskAuthorizeProgrammatic")
	},
}

// agentAuthorizeWorkLevel adds the work level to authorize's variables when --work-level was given, 0
// included (task RD3-6): the coordinator sets a task's work level on a ladder board when it authorizes it.
func agentAuthorizeWorkLevel(variables map[string]interface{}, level int, set bool) {
	if set {
		variables["workLevel"] = level
	}
}

var agentTaskHoldCmd = &cobra.Command{
	Use:   "hold <task-uuid>",
	Short: "Coordinator: put the task ON_HOLD (--reason), or park it for an operator decision (--operator --question); the hop's holder: park its hop (--operator --question)",
	Long: `The coordinator seat puts a task nobody is working ON_HOLD at COORDINATOR level, with --reason;
it is excluded from polls until the hold is lifted.

The session holding the task parks its own hop for a person with --operator --question (task RD4-5):
the task shows "awaiting the operator: <question>", the people who write the board are notified,
and the hop stays yours. A person lifts it with the answer as the note, which is recorded on the
task, and the hop resumes with you.

The coordinator seat parks a task nobody is working for a person's decision the same way, with
--operator --question (task RD4-17): in PENDING_INTAKE, QUEUED, AWAITING_COORDINATOR or DELIVERING.
Put the question, the options you see and your recommendation in it. A person answers by lifting
the hold with a note, or by anything else they do on the task (answering its questions, a
declaration, a supersede, a complete, a reopen, a cancel, a new order or work level); either is recorded
as the answer, reading "<action> by <person>: <note>", and the task returns to the state it was
parked from, so a DELIVERING task goes on delivering, before the action moves it on if it does.
A delivery that needs a role's work again (its PR no longer merges) is not parked: it is reopened
to that role with task reopen --role --reason.
Until then every task verb a session runs on it is refused (declare-delivery, --abandoned, supersedepr,
unlinkpr, complete, reopen, cancel, order, work-level and the rest), except task linkpr, which is accepted,
recorded on the decision and posted as an INFO; it does not answer the question (task RD4-19).
A DELIVERING task is parked only this way.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runHold(args[0])
	},
}

var (
	taskLiftRole       string
	taskLiftNote       string
	taskEscalateReason string
)

// liftHoldVars are the variables of a coordinator's hold lift: the role only when one is named,
// so a lift without --role lets routing pick, as before (task 4c566d0d); the note only when
// given (task c0a2134c).
func liftHoldVars(task, session, role, note string) map[string]interface{} {
	vars := map[string]interface{}{"taskUuid": task, "sessionUuid": session}
	if r := strings.TrimSpace(role); r != "" {
		vars["role"] = r
	}
	if n := strings.TrimSpace(note); n != "" {
		vars["note"] = n
	}
	return vars
}

// escalateHoldVars are the variables of a coordinator's escalation (task c0a2134c).
func escalateHoldVars(task, session, reason string) (map[string]interface{}, error) {
	r := strings.TrimSpace(reason)
	if r == "" {
		return nil, fmt.Errorf("--reason is required: say what the operator is to decide")
	}
	return map[string]interface{}{"taskUuid": task, "sessionUuid": session, "reason": r}, nil
}

var agentTaskLiftholdCmd = &cobra.Command{
	Use:   "lifthold <task-uuid>",
	Short: "Coordinator: lift a hold; the task routes on from its last hop, or to --role",
	Long: `Lifts a COORDINATOR-level hold. The task routes on from its last hop, as routing would
have routed it; --role names an active role on the board to send it to instead. --note says why,
on the board feed.

A no-progress or cycle-cap stop parks at COORDINATOR level first when the board allows it (the
default): lifting it routes past the stop once. One lift per stop kind per task; the next
identical stop is the operator's. If it is a judgement call, escalate instead.

An OPERATOR hold (a second loop stop, a budget stop, a person's hold) is the operator's to lift.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGqlCompact(rearm.AgentTaskLiftHoldProgrammatic_Operation, liftHoldVars(args[0], taskSessionUuid, taskLiftRole, taskLiftNote), "agentTaskLiftHoldProgrammatic")
	},
}

var agentTaskEscalateCmd = &cobra.Command{
	Use:   "escalate <task-uuid>",
	Short: "Coordinator: hand a COORDINATOR-level hold to the operator, with your recommendation",
	Long: `Moves a COORDINATOR-level hold to OPERATOR level: the hold keeps what it said, with --reason
after it, and the board posts an ALERT naming both. For a judgement call -- two roles disagree, an
item needs accepting. Refused on any other hold.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		vars, err := escalateHoldVars(args[0], taskSessionUuid, taskEscalateReason)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		runGqlCompact(rearm.AgentTaskEscalateHoldProgrammatic_Operation, vars, "agentTaskEscalateHoldProgrammatic")
	},
}

var agentTaskRequireReviewCmd = &cobra.Command{
	Use:   "requirereview <task-uuid>",
	Short: "Coordinator: require human review of the task's next sign-off (add-only; clearing is operator-only)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGqlCompact(rearm.AgentTaskRequireHumanReviewProgrammatic_Operation, map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid}, "agentTaskRequireHumanReviewProgrammatic")
	},
}

var agentTaskOrderCmd = &cobra.Command{
	Use:   "order <task-uuid>",
	Short: "Coordinator: re-prioritize a task",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGqlCompact(rearm.AgentTaskOrderProgrammatic_Operation, map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid, "orderIndex": taskOrder}, "agentTaskOrderProgrammatic")
	},
}

var agentTaskWorkLevelCmd = &cobra.Command{
	Use:   "work-level <task>",
	Short: "Coordinator: set a task's work level, a rung of the board's ladder, or --clear so it reads the default",
	Long: `Coordinator: set a task's work level, a rung of the board's ladder, or --clear so it reads the default.

<task> is a task key such as TPF-42, or its uuid.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		vars, err := workLevelVariables(args[0], taskLevel, cmd.Flags().Changed("work-level"), taskLevelClear)
		if err != nil {
			fail(err.Error())
		}
		vars["sessionUuid"] = taskSessionUuid
		runGqlCompact(rearm.AgentTaskSetWorkLevelProgrammatic_Operation, vars, "agentTaskSetWorkLevelProgrammatic")
	},
}

var agentTaskSplitCmd = &cobra.Command{
	Use:   "split <task-uuid>",
	Short: "Coordinator: split into PENDING_INTAKE children (authorize each separately)",
	Long: `Splits a task into PENDING_INTAKE children, given as --children-json: a list of
{"title", "description", "externalRef", "sourceUrl", "workLevel", "producesComponent",
"dependsOnSiblingIndexes", "designFromParent"}. Each title is one line of at most
120 characters; the rest goes in the child's description.

designFromParent (boolean, default false): build the child from the parent's
reviewed design; it skips its design stage and goes to the build role.

--from-request takes the children a role proposed when it returned the task
with --reason SPLIT (task show prints them under splitRequest); the server
reads the list sent, not the request, so pass your own --children-json to split
differently. A proposed child's designFromParent is copied with it (task brief
marks such a title [design from parent]); leave it out of your own
--children-json to drop it.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		children, err := splitChildren(args[0], taskChildrenJson, cmd.Flags().Changed("children-json"), taskSplitFromRequest, readTaskForSplit)
		if errors.Is(err, errSplitNeedsChildren) {
			fmt.Fprintln(os.Stderr, "rearm:", err)
			os.Exit(1)
		}
		if err != nil {
			printRefusal(err)
			os.Exit(1)
		}
		runGqlCompact(rearm.AgentTaskSplitProgrammatic_Operation, map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid, "children": children}, "agentTaskSplitProgrammatic")
	},
}

var agentTaskCompleteCmd = &cobra.Command{
	Use:   "complete <task-uuid>",
	Short: "Coordinator: complete the task (requires children complete)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		variables := map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid}
		if taskNote != "" {
			variables["note"] = taskNote
		}
		runGqlCompact(rearm.AgentTaskCompleteProgrammatic_Operation, variables, "agentTaskCompleteProgrammatic")
	},
}

var agentTaskCancelCmd = &cobra.Command{
	Use:   "cancel <task-uuid>",
	Short: "Coordinator: cancel the task (terminal)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		variables := map[string]interface{}{"taskUuid": args[0], "sessionUuid": taskSessionUuid}
		if taskNote != "" {
			variables["note"] = taskNote
		}
		runGqlCompact(rearm.AgentTaskCancelProgrammatic_Operation, variables, "agentTaskCancelProgrammatic")
	},
}

var agentTaskReopenCmd = &cobra.Command{
	Use:   "reopen <task-uuid>",
	Short: "Coordinator: send a COMPLETED or DELIVERING task back to a role, with a reason (e.g. its PR no longer merges)",
	Long: `Sends a COMPLETED or DELIVERING task back to an active role. The role's earlier passes stop counting,
and whoever read its part re-runs once the redone hop republishes. A cancelled task is not
reopened; register a new one. A round the budget does not cover holds for an operator.

A DELIVERING task whose PR no longer merges, typically because the base moved, is reopened to the
role that redoes the work, not parked: a park for the operator returns the task to DELIVERING when
it is answered. A task the seat parked for the operator is not reopened by the seat; a person's
reopen answers the park.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGqlCompact(rearm.AgentTaskReopenProgrammatic_Operation,
			reopenVariables(args[0], taskSessionUuid, taskRole, taskReopenReason), "agentTaskReopenProgrammatic")
	},
}

// taskStatusHelp lists every task status a list can filter on. DELIVERING is a task whose roles
// have all passed and whose linked PR has not merged yet.
const taskStatusHelp = "PENDING_INTAKE | QUEUED | ASSIGNED | AWAITING_COORDINATOR | ON_HOLD | DELIVERING | COMPLETED | CANCELLED"

// reopenVariables is the reopen mutation's input: every field is required by the server.
func reopenVariables(task, session, role, reason string) map[string]interface{} {
	return map[string]interface{}{"taskUuid": task, "sessionUuid": session, "role": role, "reason": reason}
}

var agentTaskBindrefCmd = &cobra.Command{
	Use:   "bindref <task-uuid>",
	Short: "Bind a draft split child's tracker ref once its issue exists",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		variables := map[string]interface{}{"taskUuid": args[0], "externalRef": taskExternalRef}
		if taskSourceUrl != "" {
			variables["sourceUrl"] = taskSourceUrl
		}
		runGqlCompact(rearm.AgentTaskBindExternalRefProgrammatic_Operation, variables, "agentTaskBindExternalRefProgrammatic")
	},
}

var agentTaskLinkprCmd = &cobra.Command{
	Use:   "linkpr <task-uuid>",
	Short: "Attach a delivering pull-request URL to the task",
	Long: `Attaches a delivering pull-request URL to the task.

On a task the coordinator seat parked for the operator (task hold --operator --question) the link
is accepted too, recorded on the decision as the PR, your key's agent and the time, and posted as
an INFO; it does not answer the question or lift the hold (task RD4-19). A person who will
supersede a PR links its replacement first. The reverse is task unlinkpr; linking a PR the task
unlinked stamps its record, and the PR comes back with its newest declaration.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		runGqlCompact(rearm.AgentTaskLinkPrProgrammatic_Operation, map[string]interface{}{"taskUuid": args[0], "prUrl": taskPrUrl}, "agentTaskLinkPrProgrammatic")
	},
}

// taskShowRequest is the read task show sends: one task as before, or several in one request (task
// cc14f4cb), in the order given, printed as an array.
func taskShowRequest(uuids []string) (string, map[string]interface{}, string) {
	// Each PR's baseMovedBy is read too (task RD4-2); printBaseMoved turns it into a line.
	if len(uuids) == 1 {
		return withBaseMovedBy(rearm.AgentTaskProgrammatic_Operation), map[string]interface{}{"taskUuid": uuids[0]}, "agentTaskProgrammatic"
	}
	return withBaseMovedBy(rearm.AgentTasksByUuidProgrammatic_Operation), map[string]interface{}{"taskUuids": uuids}, "agentTasksByUuidProgrammatic"
}

var agentTaskShowCmd = &cobra.Command{
	Use:   "show <task-uuid> [<task-uuid>...]",
	Short: "Show a task, or several in one request, with assignment, sign-offs and returns",
	Long: `Shows one task, or several in one request (at most 100), printed as an array in the order
given; a task the key cannot read is absent. To read a board's tasks by status use task list, one
request for all of them: reading tasks one by one spends the rate limit.

A queued task that is not being taken says why on stderr (notTaken), as do a standing same-agent
allowance and each sign-off made under one (task allow-same-agent).`,
	Args: cobra.RangeArgs(1, 100),
	Run: func(cmd *cobra.Command, args []string) {
		op, vars, key := taskShowRequest(args)
		// With --session, what it prints is recorded as read by that session (RD2-34): the acknowledgement its
		// sign-off sends. Without it, nothing is recorded.
		read := runTaskShowRead(op, vars, key)
		rememberSeenFromRead(taskShowSession, read)
		printBaseMoved(read)
		printWaiverLines(read)
		printCarriedDesign(read)
		printConditionSkips(read)
		printAnswerConfirmations(read)
		printSameAgent(read)
	},
}

// taskListVariables is the task list read's variables (task 9540d3b6): a board, optionally a
// status, and optionally an RFC 3339 instant, checked here so a typo is refused before the call.
func taskListVariables(board, status, changedSince string) (map[string]interface{}, error) {
	variables := map[string]interface{}{"boardUuid": board}
	if status != "" {
		variables["status"] = status
	}
	if changedSince != "" {
		if _, err := time.Parse(time.RFC3339Nano, changedSince); err != nil {
			return nil, fmt.Errorf("--changed-since takes an RFC 3339 instant, such as a task's updatedAt (2026-09-26T03:29:08.471Z): %w", err)
		}
		variables["changedSince"] = changedSince
	}
	return variables, nil
}

var agentTaskListCmd = &cobra.Command{
	Use:   "list",
	Short: "List a board's tasks, optionally by status or by what changed since an instant",
	Long: `Lists a board's tasks, each with its updatedAt.

With --changed-since, only the tasks that changed at or after the instant, oldest change first:
keep the last one's updatedAt as the next --changed-since. The board's events carry what needs a
person; forward hand-overs, authorizes and assignments post no event, so this is how a follower
sees them. A poll is 'board events --after <seq>' plus 'task list --changed-since <updatedAt>'.`,
	Run: func(cmd *cobra.Command, args []string) {
		if taskBoardUuid != "" {
			taskBoardUuid = boardArg(taskBoardUuid)
		}
		variables, err := taskListVariables(taskBoardUuid, taskStatusFilter, taskChangedSince)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		read := runGqlTasksRead(rearm.AgentTasksProgrammatic_Operation, withListFilters(variables, taskListGroup, taskListTags),
			"agentTasksProgrammatic")
		printPassedOverSummary(read)
	},
}

func init() {
	// board flags
	agentBoardCoordinateCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Calling session uuid — required")
	_ = agentBoardCoordinateCmd.MarkPersistentFlagRequired("session")
	for _, c := range []*cobra.Command{agentBoardPauseCmd, agentBoardResumeCmd} {
		c.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Coordinator seat session uuid — required")
		c.PersistentFlags().StringVar(&taskPauseReason, "reason", "", "Pause reason")
		_ = c.MarkPersistentFlagRequired("session")
	}
	agentBoardRoleconfigSetCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Coordinator seat session uuid — required")
	agentBoardRoleconfigSetCmd.PersistentFlags().StringVar(&roleName, "name", "", "Role name — required")
	agentBoardRoleconfigSetCmd.PersistentFlags().StringVar(&rolePrompt, "prompt", "", "Role prompt text")
	agentBoardRoleconfigSetCmd.PersistentFlags().StringVar(&rolePromptFile, "prompt-file", "", "File containing the role prompt (wins over --prompt)")
	agentBoardRoleconfigSetCmd.PersistentFlags().IntVar(&roleOrder, "order", 0, "Advisory routing order")
	agentBoardRoleconfigSetCmd.PersistentFlags().IntVar(&roleWipLimit, "wip-limit", 0, "Per-role concurrent assignment cap (0 = uncapped)")
	agentBoardRoleconfigSetCmd.PersistentFlags().BoolVar(&roleDistinct, "require-distinct-agent", false, "Assigned agent must differ from the last sign-off's agent")
	agentBoardRoleconfigSetCmd.PersistentFlags().BoolVar(&roleInactive, "inactive", false, "Deactivate the role")
	agentBoardRoleconfigSetCmd.PersistentFlags().BoolVar(&roleCheckpoint, "coordinator-checkpoint", false, "Operator-only: before this role is queued on a task's reviewed design the task stops at the coordinator (design checkpoint; one role per board). The seat's roleconfig set is refused with the operator-only message, true or false: a person sets or clears it in the board file (coordinatorCheckpoint: true|false) applied with rearm agent board apply under a personal key, or in the UI")
	agentBoardRoleconfigSetCmd.PersistentFlags().StringSliceVar(&roleRunWhenAny, "run-when-tagged-any", nil, "Routing queues this OPTIONAL role only on a task carrying any of these tag keys (comma-separated or repeated); with --run-when-tagged-none, both must hold. Sent as the whole condition with --run-when-tagged-none, so give both lists together: a list left out is sent empty. The server lower-cases the keys and refuses a REQUIRED role, the role carrying the coordinator checkpoint, a key that is not a tag key, a key in both lists, or more than 20 keys. To run the role on a task anyway, name it with the verb the task's state admits: task hold then task lifthold --role while QUEUED, task authorize --role while AWAITING_COORDINATOR, task reopen --role --reason once COMPLETED or DELIVERING")
	agentBoardRoleconfigSetCmd.PersistentFlags().StringSliceVar(&roleRunWhenNone, "run-when-tagged-none", nil, "Routing passes this OPTIONAL role over on a task carrying any of these tag keys (comma-separated or repeated); with --run-when-tagged-any, both must hold. Sent as the whole condition with --run-when-tagged-any, so give both lists together: a list left out is sent empty")
	agentBoardRoleconfigSetCmd.PersistentFlags().BoolVar(&roleRunWhenClear, "run-when-clear", false, "Clear the role's runWhen condition: the role runs on every task again. Alone, without --run-when-tagged-any or --run-when-tagged-none")
	_ = agentBoardRoleconfigSetCmd.MarkPersistentFlagRequired("session")
	_ = agentBoardRoleconfigSetCmd.MarkPersistentFlagRequired("name")

	// task flags
	agentTaskRegisterCmd.PersistentFlags().StringVar(&taskBoardUuid, "board", "", "The board's uuid or name — required")
	agentTaskRegisterCmd.PersistentFlags().StringVar(&taskExternalRef, "external-ref", "", "Tracker ref, e.g. github:owner/repo#123")
	agentTaskRegisterCmd.PersistentFlags().StringVar(&taskTitle, "title", "", "Task title, one line of at most 120 characters — required")
	agentTaskRegisterCmd.PersistentFlags().StringVar(&taskDescription, "description", "", "What the task is, beyond its title (at most 4000 characters)")
	agentTaskRegisterCmd.PersistentFlags().IntVar(&taskLevel, "work-level", 0, "The task's work level, a rung of the board's ladder (refused on a board without one); left out, it reads the default")
	agentTaskRegisterCmd.PersistentFlags().StringVar(&taskSourceUrl, "source-url", "", "Human-clickable tracker URL")
	agentTaskRegisterCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Registering session (intake provenance)")
	_ = agentTaskRegisterCmd.MarkPersistentFlagRequired("board")
	_ = agentTaskRegisterCmd.MarkPersistentFlagRequired("title")

	agentTaskNextCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Calling session uuid — required")
	agentTaskNextCmd.PersistentFlags().StringVar(&taskBoardUuid, "board", "", "Restrict the poll to one board (its uuid or name)")
	agentTaskNextCmd.PersistentFlags().StringSliceVar(&taskRoles, "role", nil,
		"Role this agent can take (name or uuid); repeatable. Only tasks for these roles are offered")
	agentTaskAssignCmd.PersistentFlags().StringSliceVar(&taskRoles, "role", nil,
		"Roles this agent declared; defaults to what the last `task next` declared for this session")
	_ = agentTaskNextCmd.MarkPersistentFlagRequired("session")
	addPromptFlags(agentTaskNextCmd, &nextPromptFlags)
	addPromptFlags(agentTaskAssignCmd, &assignPromptFlags)
	addPromptFlags(agentBoardCoordinateCmd, &coordinatePromptFlags)

	for _, c := range []*cobra.Command{agentTaskAssignCmd, agentTaskSignoffCmd, agentTaskReturnCmd,
		agentTaskAuthorizeCmd, agentTaskOrderCmd, agentTaskWorkLevelCmd, agentTaskSplitCmd, agentTaskCompleteCmd, agentTaskCancelCmd,
		agentTaskReopenCmd} {
		c.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Calling session uuid — required")
		_ = c.MarkPersistentFlagRequired("session")
	}
	agentTaskSignoffCmd.PersistentFlags().StringVar(&taskOutcome, "outcome", "", "PASSED | REJECTED — required")
	agentTaskSignoffCmd.PersistentFlags().StringVar(&taskNote, "note", "", "Sign-off note")
	agentTaskSignoffCmd.PersistentFlags().StringSliceVar(&taskSeen, "seen", nil,
		"Task documents read by other means than task show or assign; added to what they recorded")
	agentTaskSignoffCmd.PersistentFlags().BoolVar(&taskNoChange, "no-change", false,
		"On a PASSED that answers: your round changes nothing to build. Answering a review item about your own"+
			" document, the task goes back to whoever filed it instead of to the role that builds from the round."+
			" Answering a question, the task stops at the coordinator, who confirms it (earlier reviews stand; back to"+
			" the asker unless another pass is stale, which is reviewed first) or refuses it (reviewed as a change);"+
			" without the flag an answer is reviewed before the asker gets it")
	agentTaskSignoffCmd.PersistentFlags().BoolVar(&taskNoCode, "no-code", false,
		"On a PASSED: this round changed no code (a note-only round). Where CI registers the task's PRs, a pass by a"+
			" role that pushes code is refused while no linked PR moved since the assignment; this says why none did")
	agentTaskSignoffCmd.PersistentFlags().BoolVar(&taskNoSplit, "no-split", false,
		"On a PASSED by the role that produced the design, with --note: the design fits one coder pass; recorded on"+
			" the task as a checkpoint waiver by this role, per design round, so a coordinator checkpoint before the"+
			" next building role does not stop the task. Needs a one-line --note saying why; refused on REJECTED and"+
			" by any other role; recorded but ignored where the board's architectCheckpointWaiver is off")
	agentTaskShowCmd.Flags().StringVar(&taskShowSession, "session", "",
		"Session reading the task: its sign-off acknowledges the shown documents. Without it, nothing is recorded")
	agentTaskSignoffCmd.PersistentFlags().StringSliceVar(&taskOutputs, "outputs", nil,
		"Document releases produced by this hop; defaults to what `doc publish` recorded")
	_ = agentTaskSignoffCmd.MarkPersistentFlagRequired("outcome")
	agentTaskReturnCmd.PersistentFlags().StringSliceVar(&taskOutputs, "outputs", nil,
		"Document releases produced before returning; defaults to what `doc publish` recorded")
	agentTaskReturnCmd.PersistentFlags().StringVar(&taskReturnReason, "reason", "", "Return reason enum — required")
	agentTaskReturnCmd.PersistentFlags().StringVar(&taskReturnDesc, "description", "", "Free-text detail (required for OTHER and SPLIT)")
	agentTaskReturnCmd.PersistentFlags().StringVar(&taskReturnChildrenJson, "children-json", "",
		`JSON array of the children you propose, with --reason SPLIT: '[{"title":"part 1"},{"title":"part 2","dependsOnSiblingIndexes":[0]}]' (the shape task split takes)`)
	_ = agentTaskReturnCmd.MarkPersistentFlagRequired("reason")
	agentTaskAuthorizeCmd.PersistentFlags().StringVar(&taskRole, "role", "", "Role to queue the task for — required")
	agentTaskAuthorizeCmd.PersistentFlags().IntVar(&taskOrder, "order", 0, "Priority order (lowest served first)")
	agentTaskAuthorizeCmd.PersistentFlags().StringSliceVar(&taskDependsOn, "depends-on", nil, "Task uuids that must be COMPLETED before this one is assignable (replaces the list)")
	agentTaskAuthorizeCmd.PersistentFlags().StringVar(&taskStrength, "required-strength", "",
		"Raise the model strength this task needs above its role's floor (raise only)")
	agentTaskAuthorizeCmd.PersistentFlags().StringVar(&taskBudget, "budget", "",
		"Seed what the task may spend, in dollars (only when it has no budget yet)")
	agentTaskAuthorizeCmd.PersistentFlags().IntVar(&taskLevel, "work-level", 0,
		"Set the task's work level, a rung of the board's ladder (refused on a board without one); left out, unchanged")
	agentTaskAuthorizeCmd.PersistentFlags().StringVar(&taskNote, "note", "",
		`With a split request on the task: why it is sent on rather than split (recorded on the request and on the AUTHORIZE row, posted as an INFO, printed by the requester's next task brief); left out, the request is declined with "authorized for <role>"`)
	_ = agentTaskAuthorizeCmd.MarkPersistentFlagRequired("role")
	agentTaskHoldCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "",
		"Calling session uuid: the coordinator seat, or with --operator the session holding the task — required")
	agentTaskRequireReviewCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Coordinator seat session uuid — required")
	agentTaskHoldCmd.PersistentFlags().StringVar(&taskNote, "reason", "", "Why the task waits for a human (the seat's hold) — required without --operator")
	_ = agentTaskHoldCmd.MarkPersistentFlagRequired("session")
	agentTaskLiftholdCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Coordinator seat session uuid — required")
	_ = agentTaskLiftholdCmd.MarkPersistentFlagRequired("session")
	agentTaskLiftholdCmd.Flags().StringVar(&taskLiftRole, "role", "", "Route the task to this role instead of the one routing would pick")
	agentTaskLiftholdCmd.Flags().StringVar(&taskLiftNote, "note", "", "Why, posted to the board feed with the lift")
	agentTaskEscalateCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Coordinator seat session uuid — required")
	_ = agentTaskEscalateCmd.MarkPersistentFlagRequired("session")
	agentTaskEscalateCmd.Flags().StringVar(&taskEscalateReason, "reason", "", "Your recommendation: what the operator is to decide — required")
	_ = agentTaskEscalateCmd.MarkFlagRequired("reason")
	agentBoardPosteventCmd.PersistentFlags().StringVar(&taskSessionUuid, "session", "", "Coordinator seat session uuid — required")
	agentBoardPosteventCmd.PersistentFlags().StringVar(&taskEventKind, "kind", "INFO", "ALERT | INFO")
	agentBoardPosteventCmd.PersistentFlags().StringVar(&taskNote, "message", "", "Notice text — required")
	_ = agentBoardPosteventCmd.MarkPersistentFlagRequired("session")
	_ = agentBoardPosteventCmd.MarkPersistentFlagRequired("message")
	agentTaskOrderCmd.PersistentFlags().IntVar(&taskOrder, "order", 0, "Priority order — required")
	agentTaskWorkLevelCmd.PersistentFlags().IntVar(&taskLevel, "work-level", 0, "The task's work level, a rung of the board's ladder")
	agentTaskWorkLevelCmd.PersistentFlags().BoolVar(&taskLevelClear, "clear", false, "Clear it: the task reads the board's default work level")
	_ = agentTaskOrderCmd.MarkPersistentFlagRequired("order")
	agentTaskSplitCmd.PersistentFlags().StringVar(&taskChildrenJson, "children-json", "", `JSON array of children, e.g. '[{"title":"part 1"}]'`)
	agentTaskSplitCmd.PersistentFlags().BoolVar(&taskSplitFromRequest, "from-request", false,
		"Split with the children the task's split request proposes (a return with --reason SPLIT); --children-json, when also given, wins")
	agentTaskCompleteCmd.PersistentFlags().StringVar(&taskNote, "note", "", "Completion note")
	agentTaskCancelCmd.PersistentFlags().StringVar(&taskNote, "note", "", "Cancellation reason")
	agentTaskReopenCmd.PersistentFlags().StringVar(&taskRole, "role", "", "Role that must redo its part — required")
	agentTaskReopenCmd.PersistentFlags().StringVar(&taskReopenReason, "reason", "", "Why the delivery cannot land — required")
	_ = agentTaskReopenCmd.MarkPersistentFlagRequired("role")
	_ = agentTaskReopenCmd.MarkPersistentFlagRequired("reason")
	agentTaskBindrefCmd.PersistentFlags().StringVar(&taskExternalRef, "external-ref", "", "Tracker ref — required")
	agentTaskBindrefCmd.PersistentFlags().StringVar(&taskSourceUrl, "source-url", "", "Human-clickable tracker URL")
	_ = agentTaskBindrefCmd.MarkPersistentFlagRequired("external-ref")
	agentTaskLinkprCmd.PersistentFlags().StringVar(&taskPrUrl, "pr-url", "", "Pull request URL — required")
	_ = agentTaskLinkprCmd.MarkPersistentFlagRequired("pr-url")
	agentTaskListCmd.PersistentFlags().StringVar(&taskBoardUuid, "board", "", "The board's uuid or name — required")
	agentTaskListCmd.PersistentFlags().StringVar(&taskStatusFilter, "status", "", taskStatusHelp)
	agentTaskListCmd.PersistentFlags().StringVar(&taskChangedSince, "changed-since", "",
		"Only tasks changed at or after this RFC 3339 instant, oldest change first (a task's updatedAt)")
	_ = agentTaskListCmd.MarkPersistentFlagRequired("board")

	agentBoardRoleconfigCmd.AddCommand(agentBoardRoleconfigSetCmd)
	agentBoardRoleconfigCmd.AddCommand(agentBoardRoleconfigListCmd)
	agentBoardCmd.AddCommand(agentBoardListCmd)
	agentBoardCmd.AddCommand(agentBoardShowCmd)
	agentBoardCmd.AddCommand(agentBoardSnapshotCmd)
	agentBoardCmd.AddCommand(agentBoardCoordinateCmd)
	agentBoardCmd.AddCommand(agentBoardPauseCmd)
	agentBoardCmd.AddCommand(agentBoardResumeCmd)
	agentBoardCmd.AddCommand(agentBoardPosteventCmd)
	agentBoardCmd.AddCommand(agentBoardRoleconfigCmd)

	agentTaskCmd.AddCommand(agentTaskRegisterCmd)
	agentTaskCmd.AddCommand(agentTaskNextCmd)
	agentTaskCmd.AddCommand(agentTaskAssignCmd)
	agentTaskCmd.AddCommand(agentTaskSignoffCmd)
	agentTaskCmd.AddCommand(agentTaskReturnCmd)
	agentTaskCmd.AddCommand(agentTaskAuthorizeCmd)
	agentTaskCmd.AddCommand(agentTaskOrderCmd)
	agentTaskCmd.AddCommand(agentTaskWorkLevelCmd)
	agentTaskCmd.AddCommand(agentTaskHoldCmd)
	agentTaskCmd.AddCommand(agentTaskLiftholdCmd)
	agentTaskCmd.AddCommand(agentTaskEscalateCmd)
	agentTaskCmd.AddCommand(agentTaskRequireReviewCmd)
	agentTaskCmd.AddCommand(agentTaskSplitCmd)
	agentTaskCmd.AddCommand(agentTaskCompleteCmd)
	agentTaskCmd.AddCommand(agentTaskCancelCmd)
	agentTaskCmd.AddCommand(agentTaskReopenCmd)
	agentTaskCmd.AddCommand(agentTaskBindrefCmd)
	agentTaskCmd.AddCommand(agentTaskLinkprCmd)
	agentTaskCmd.AddCommand(agentTaskShowCmd)
	agentTaskCmd.AddCommand(agentTaskListCmd)

	agentCmd.AddCommand(agentBoardCmd)
	agentCmd.AddCommand(agentTaskCmd)
}

// resolveOutputs picks the document releases to send with a sign-off or return.
//
// An explicit --outputs wins; otherwise the ones `doc publish` recorded in this hop on this task (task
// RD4-7). The hop's entry is started empty at `task assign` and dropped once the sign-off or return is
// accepted, so a sign-off never carries what an earlier hop of the same session published, and a refused
// one keeps them for the retry.
func resolveOutputs(sessionUuid, taskUuid string) []string {
	if len(taskOutputs) > 0 {
		return taskOutputs
	}
	return hopOutputsFor(sessionUuid, taskUuid)
}

// assignedAtOf is the assignment's assignedAt in an assign response, or empty.
func assignedAtOf(assigned interface{}) string {
	m, _ := assigned.(map[string]interface{})
	task, _ := m["task"].(map[string]interface{})
	a, _ := task["assignment"].(map[string]interface{})
	return str(a["assignedAt"])
}
