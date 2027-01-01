//go:generate python3 ../../tests/generate-cli.py
package manager

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

type cliInvocation struct {
	args           []string
	jsonOutput     bool
	idempotencyKey string
}

type cliOptionHelp struct {
	Syntax      string `json:"syntax"`
	Description string `json:"description"`
}

type cliArgumentHelp struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type cliCommandHelp struct {
	Generated   bool              `json:"generated,omitempty"`
	Name        string            `json:"name"`
	Invocation  string            `json:"invocation"`
	Summary     string            `json:"summary"`
	Description string            `json:"description"`
	Arguments   []cliArgumentHelp `json:"arguments,omitempty"`
	Options     []cliOptionHelp   `json:"options"`
	JSONOutput  string            `json:"json_output"`
	Examples    []string          `json:"examples"`
}

type cliHelpDocument struct {
	Program     string           `json:"program"`
	Summary     string           `json:"summary"`
	Usage       []string         `json:"usage"`
	Commands    []cliCommandHelp `json:"commands"`
	ExitStatus  []cliOptionHelp  `json:"exit_status"`
	FurtherHelp string           `json:"further_help"`
}

var jsonOptionHelp = cliOptionHelp{
	Syntax:      "--json",
	Description: "Emit machine-readable JSON. Service mode emits one JSON object per log line; all one-shot commands emit one JSON document.",
}

var commandHelp = buildCatalog([]cliCommandHelp{
	{
		Name:        "service",
		Invocation:  "kmonad-device-manager [--json]",
		Summary:     "Run the foreground manager service.",
		Description: "Continuously discover .kbd files, wait for configured input devices, validate configurations, and supervise one KMonad process per available keyboard. Linux supports per-device evdev mappings. Experimental macOS and Windows shared supervision accepts one external or managed mapping using iokit-name or low-level-hook respectively. Multiple files conflict. Status, snapshots, events, manager get and configuration list/read are available. Physical device IDs never select shared capture. It is the default invocation used by the systemd user service and runs until it receives SIGINT or SIGTERM.",
		Options:     []cliOptionHelp{jsonOptionHelp},
		JSONOutput:  "With --json, operational logs are JSON Lines written to standard error. Each line contains time, event, message, and event-specific fields. KMonad stdout/stderr is wrapped as kmonad_stdout/kmonad_stderr events with an output field. This is equivalent to KMONAD_LOG_FORMAT=json for that invocation.",
		Examples: []string{
			"kmonad-device-manager",
			"kmonad-device-manager --json",
		},
	},
	{
		Name:        "doctor",
		Invocation:  "kmonad-device-manager --doctor [--json]",
		Summary:     "Check whether the system is ready to run configured keyboards.",
		Description: "Check the active backend, KMonad availability, manager settings, Linux input/uinput permissions and groups where applicable, configuration security, configured device availability, KMonad dry-run parsing, and user-service state. Unsupported platform backends produce a platform_unsupported diagnostic that identifies the detected platform and backend. Disconnected configured keyboards are waiting conditions; required setup failures produce a nonzero exit status.",
		Options:     []cliOptionHelp{jsonOptionHelp},
		JSONOutput:  "Returns command, config_dir, healthy, failures, waiting, and checks. Every check is a Diagnostic with stable ID, severity, reason_code, summary, remediation, and an optional affected resource.",
		Examples: []string{
			"kmonad-device-manager --doctor",
			"kmonad-device-manager --doctor --json",
		},
	},
	{
		Name:        "status",
		Invocation:  "kmonad-device-manager --status [--json]",
		Summary:     "Show the authoritative runtime snapshot published by the manager.",
		Description: "Verify that the status file belongs to the currently running manager, then report every known configuration with connection, health, process, retry, and failure details. Exit status 3 means the manager is not running.",
		Options: []cliOptionHelp{
			jsonOptionHelp,
		},
		JSONOutput: "Returns the complete status document, including manager identity, update time, configuration directory, and configuration records. Errors are emitted as JSON error objects on standard error.",
		Examples: []string{
			"kmonad-device-manager --status",
			"kmonad-device-manager --status --json",
		},
	},
	{
		Name:        "ps",
		Invocation:  "kmonad-device-manager ps [--json]",
		Summary:     "Show manager status using a process-list-style alias.",
		Description: "Alias for --status. It reads and verifies the same atomic runtime snapshot and has identical fields, output formats, and exit statuses.",
		Options:     []cliOptionHelp{jsonOptionHelp},
		JSONOutput:  "Identical to --status --json.",
		Examples: []string{
			"kmonad-device-manager ps",
			"kmonad-device-manager ps --json",
		},
	},
	{
		Name:        "devices",
		Invocation:  "kmonad-device-manager devices [--tree] [--json]",
		Summary:     "List known physical keyboard interfaces.",
		Description: "List keyboard interfaces without a running service. Linux includes known disconnected devices. On macOS and Windows, experimental read-only inventory lists present interfaces only. Connected means observable, not individually mappable. IDs may change after reconnect. --tree lists standalone keyboards when USB ancestry is unknown. Device IDs are opaque; platform paths are never displayed. Exit 0 on success, 1 on discovery or output failure, 2 on invalid usage or unsupported platform.",
		Options:     []cliOptionHelp{{"--tree", "Show present keyboards grouped by physical USB parent, including USB interfaces with no keyboard input. Inputs without a known USB parent stand alone."}, jsonOptionHelp},
		JSONOutput:  "Returns a devices array. Each device contains an opaque ID, display name, vendor, product, serial when available, availability, identity stability, configuration claim data, and a stable reason code. With --tree, returns parents with nested interfaces and keyboard IDs. Use the leaf keyboard ID for observation or Linux mapping.",
		Examples: []string{
			"kmonad-device-manager devices",
			"kmonad-device-manager devices --json",
			"kmonad-device-manager devices --tree --json",
		},
	},
	{
		Name:        "manager",
		Invocation:  "kmonad-device-manager manager get [--json]",
		Summary:     "Read public manager metadata, limits, and capabilities.",
		Description: "Ask the running manager for public API, manager, KMonad, platform, and backend version/compatibility information; per-instance server ID; health; state revision; resumable event cursor; configured public limits; capability availability; and feature limitations. This read does not discover devices, change configuration state, or affect reconciliation.",
		Options:     []cliOptionHelp{jsonOptionHelp},
		JSONOutput:  "Returns api_versions, manager_version, server_id, platform, platform_version, backend, backend_version, kmonad, state_revision, event_cursor, limits, capabilities, limitations, and health. kmonad.source identifies the bundled, system, or override engine. Errors are JSON objects on standard error.",
		Examples: []string{
			"kmonad-device-manager manager get",
			"kmonad-device-manager manager get --json",
		},
	},
	{
		Generated:   true,
		Name:        "settings",
		Invocation:  "kmonad-device-manager settings ACTION CONFIGURATION_ID [JSON|FILE] [--json]",
		Summary:     "Manage per-keyboard engine preferences.",
		Description: "Changes to a running keyboard require a validated restart; failed activation restores previous preferences. Stopped keyboards use saved settings on next start. Built-in Linux focus tracking uses SWAYSOCK or I3SOCK; mouse movement requires KDM_MOUSE_DEVICE in the service environment. A trusted reporter in KDM_ENGINE_SETTINGS takes precedence. Exit 0 for a successful read or save, 1 on request failure, 2 for invalid arguments.",
		Arguments: []cliArgumentHelp{
			{Name: "ACTION", Description: "get reads preferences, set replaces them, reset restores service defaults, reset-state clears saved base and offset (restarts an active persistent mapping), export prints preferences as JSON, import replaces them from FILE."},
			{Name: "CONFIGURATION_ID", Description: "Opaque ID from config list."},
			{Name: "FILE", Description: "Local JSON preferences file for import, up to 16 KiB plus a trailing newline. Paths stay on the client."},
			{Name: "JSON", Description: "Required only for set. JSON object with optional booleans control (request a compatible control pipe), persist (remember base and tapping-term offset), statistics (collect typing activity), apps (app ID or title alias to layer object) mouse_layer (movement layer name), mouse_timeout_ms (1–60000, 0 uses 800 ms) and titles (ordered app, pattern, alias objects; first matching title glob selects an apps alias). Timeout and title options require the built-in reporter. Omitted values are false or empty; bundled control is always available."},
		},
		Options:    []cliOptionHelp{jsonOptionHelp},
		JSONOutput: "Returns settings, override, reporter_configured, detected engine_features and active control, stream, persistence, statistics and reporter flags. Export returns only the portable settings object. JSON errors go to stderr.",
		Examples: []string{
			"kmonad-device-manager settings get cfg_0123 --json",
			`kmonad-device-manager settings set cfg_0123 '{"statistics":true,"persist":true}'`,
			`kmonad-device-manager settings set cfg_0123 '{"apps":{"firefox":"browser"},"mouse_layer":"pointer"}'`,
			`kmonad-device-manager settings set cfg_0123 '{"apps":{"docs":"reading"},"titles":[{"app":"firefox","pattern":"*Docs*","alias":"docs"}],"mouse_layer":"pointer","mouse_timeout_ms":1200}'`,
			"kmonad-device-manager settings reset cfg_0123",
			"kmonad-device-manager settings reset-state cfg_0123 --json",
			"kmonad-device-manager settings export cfg_0123 --json > preferences.json",
			"kmonad-device-manager settings import cfg_0123 preferences.json",
		},
	},
	{
		Generated:   true,
		Name:        "runtime",
		Invocation:  "kmonad-device-manager runtime ACTION CONFIGURATION_ID [VALUE] [--json]",
		Summary:     "Inspect or control a running keyboard.",
		Description: "Bundled direct Linux, macOS and Windows engines support runtime control. The privileged macOS broker does not expose control. For compatible system engines set control:true in KDM_ENGINE_SETTINGS for the layout. Exit 0 on success, 1 on runtime failure, 2 for invalid arguments. Check status before retrying a timed-out toggle.",
		Arguments: []cliArgumentHelp{{Name: "ACTION", Description: "status reads state; layers lists top-level deflayer names from the validated snapshot; base sets the fallback layer; lock and unlock check and conditionally toggle a layer lock; toggle-lock inverts it; term sets a tapping-term offset."},
			{Name: "CONFIGURATION_ID", Description: "Opaque ID from config list."},
			{Name: "VALUE", Description: "Omit for status or layers. Layer name for base, lock, unlock or toggle-lock; integer milliseconds from -60000 to 60000 for term (0 resets)."},
		},
		Options:    []cliOptionHelp{jsonOptionHelp},
		JSONOutput: "Returns base, layers, lockedLayers, keyLock, recording and termOffset. The layers action also returns available_layers; unsupported snapshot syntax returns an error. JSON errors go to stderr.",
		Examples:   []string{"kmonad-device-manager runtime status cfg_0123 --json", "kmonad-device-manager runtime layers cfg_0123 --json", "kmonad-device-manager runtime lock cfg_0123 nav", "kmonad-device-manager runtime unlock cfg_0123 nav", "kmonad-device-manager runtime base cfg_0123 gaming", "kmonad-device-manager runtime toggle-lock cfg_0123 nav", "kmonad-device-manager runtime term cfg_0123 -15"},
	},
	{
		Name:        "snapshot",
		Invocation:  "kmonad-device-manager snapshot [--json]",
		Summary:     "Read one authoritative public manager-state snapshot.",
		Description: "Ask the running manager for one coherent state view. The snapshot includes connected and known-disconnected devices, managed and read-only external configurations, retained operations, public diagnostics, manager health, and a monotonic state revision. It does not require or trigger an API client for reconciliation.",
		Options:     []cliOptionHelp{jsonOptionHelp},
		JSONOutput:  "Returns state_revision, devices, configurations, operations, diagnostics, health and optional runtime keyboard state and typing statistics. Errors are JSON objects on standard error.",
		Examples: []string{
			"kmonad-device-manager snapshot",
			"kmonad-device-manager snapshot --json",
		},
	},
	{
		Name:        "events",
		Invocation:  "kmonad-device-manager events subscribe [--after EVENT_ID --server SERVER_ID] [--json]",
		Summary:     "Stream ordered public manager state-transition events.",
		Description: "Subscribe to the running manager's ordered event stream. Supply both --after and --server or omit both for live events. Exit 0 on stream close or resync, 1 on request failure, 2 on invalid arguments. --after replays retained events strictly newer than EVENT_ID before live events. Pair it with the server_id from snapshot event_cursor using --server so a manager restart cannot silently reuse a cursor. If the server changed, history expired, the cursor is invalid, or the client falls behind, the manager emits manager.resync_required and ends the stream; fetch snapshot and subscribe again. The stream never controls or blocks reconciliation.",
		Arguments: []cliArgumentHelp{{
			Name: "EVENT_ID", Description: "Optional non-negative opaque event sequence from a prior stream; used with --after.",
		}, {
			Name: "SERVER_ID", Description: "Manager instance from the same snapshot event_cursor; required with --after.",
		}},
		Options: []cliOptionHelp{
			jsonOptionHelp,
			{Syntax: "--after EVENT_ID", Description: "Replay retained events with an ID greater than EVENT_ID before following live events."},
			{Syntax: "--server SERVER_ID", Description: "Require the server_id from snapshot event_cursor when resuming with --after."},
		},
		JSONOutput: "Writes one Event JSON object per line until the manager closes the stream or sends manager_resync_required. Errors are JSON objects on standard error.",
		Examples: []string{
			"kmonad-device-manager events subscribe --json",
			"kmonad-device-manager events subscribe --after 42 --server srv_0123 --json",
		},
	},
	{
		Name:        "identify",
		Invocation:  "kmonad-device-manager identify { start DEVICE_ID [--timeout SECONDS] | status OPERATION_ID | cancel OPERATION_ID } [--json]",
		Summary:     "Run, inspect, or cancel a keyboard keypress identification session.",
		Description: "Ask the running manager to wait for a keypress from one connected opaque device ID. Identification pauses the selected per-device mapping or the entire shared mapping, even if it targets another product. It restores the mapping after success, timeout, cancellation, or hotplug. Only one identification session may run at a time.",
		Arguments: []cliArgumentHelp{
			{Name: "DEVICE_ID", Description: "Opaque ID returned by devices; required by start."},
			{Name: "OPERATION_ID", Description: "Opaque ID returned by start; required by status and cancel."},
		},
		Options: []cliOptionHelp{
			jsonOptionHelp,
			{Syntax: "--timeout SECONDS", Description: "Start only. Wait from 1 through 30 seconds; the default is 15 seconds."},
		},
		JSONOutput: "Returns an operation object with opaque ID, state, target device resource, timestamps, reason_code, and reason. Errors are JSON objects on standard error.",
		Examples: []string{
			"kmonad-device-manager identify start dev_0123 --timeout 10",
			"kmonad-device-manager identify status op_0123 --json",
			"kmonad-device-manager identify cancel op_0123",
		},
	},
	{
		Name:        "inputscan",
		Invocation:  "kmonad-device-manager inputscan { get DEVICE_ID | probe DEVICE_ID TOKEN [--timeout SECONDS] | status OPERATION_ID | cancel OPERATION_ID } [--json]",
		Summary:     "Scan a device's key capabilities or probe one named key.",
		Description: "Read the versioned token set a connected keyboard's input node can emit (device.inputscan.get) or probe one named kmonad-v1 token by waiting for its keypress (probe). Scans are facts only: they never infer a layout, product, or geometry and never change a mapping. Scans need a readable HID descriptor on macOS and Windows. A probe pauses the selected per-device mapping or the entire shared mapping, even if it targets another product. It restores the mapping after success, timeout, cancellation, or hotplug. Only one probe session may run at a time.",
		Arguments: []cliArgumentHelp{
			{Name: "DEVICE_ID", Description: "Opaque ID returned by devices; required by get and probe."},
			{Name: "TOKEN", Description: "kmonad-v1 token to probe, for example 102nd; required by probe."},
			{Name: "OPERATION_ID", Description: "Opaque ID returned by probe; required by status and cancel."},
		},
		Options: []cliOptionHelp{
			jsonOptionHelp,
			{Syntax: "--timeout SECONDS", Description: "Probe only. Wait from 1 through 30 seconds; the default is 15 seconds."},
		},
		JSONOutput: "get returns an input scan object with opaque device ID, token namespace, sorted key token set, unmapped count, evidence generation, deterministic digest, and observed timestamp. probe, status, and cancel return an operation object like identify. Errors are JSON objects on standard error.",
		Examples: []string{
			"kmonad-device-manager inputscan get dev_0123 --json",
			"kmonad-device-manager inputscan probe dev_0123 102nd --timeout 10",
			"kmonad-device-manager inputscan status op_0123 --json",
			"kmonad-device-manager inputscan cancel op_0123",
		},
	},
	{
		Name:        "validate",
		Invocation:  "kmonad-device-manager validate { model MODEL_FILE | file KBD_FILE } [--json]",
		Summary:     "Preview a manager-owned model or KMonad candidate without applying it.",
		Description: "Exit 0 on success, 1 on blocked or rejected validation, unsuccessful mutation (including rollback), or runtime error, and 2 on invalid arguments. Completed results remain on stdout. On macOS and Windows, device_id must explicitly select scope:all or (macOS only) scope:product:NAME. Send one candidate to the running manager for bounded, side-effect-free validation. model reads a JSON managed configuration model with device_id and behavior only; file reads KMonad candidate text. The manager resolves the input device and platform-owned output, rejects model behavior that supplies defcfg or device/output forms, validates a private runtime snapshot with KMonad, and never writes the watched configuration directory or changes a running mapping.",
		Arguments: []cliArgumentHelp{
			{Name: "MODEL_FILE", Description: "Use - for standard input. JSON file containing device_id and behavior; used by model."},
			{Name: "KBD_FILE", Description: "Use - for standard input. KMonad candidate text file; used by file."},
		},
		Options:    []cliOptionHelp{jsonOptionHelp},
		JSONOutput: "Returns a validation object with outcome, reason_code, reason, and structured diagnostics. Errors are JSON objects on standard error.",
		Examples: []string{
			"kmonad-device-manager validate model candidate.json --json",
			"kmonad-device-manager validate file candidate.kbd",
		},
	},
	{
		Name:        "apply",
		Invocation:  "kmonad-device-manager apply MODEL_FILE [--name NAME] [--id CONFIGURATION_ID --revision REVISION] [--idempotency-key KEY] [--json]",
		Summary:     "Transactionally persist and activate a managed configuration model.",
		Description: "Apply is shorthand for config create or config update. Retry with the original command to preserve the idempotency key binding. Exit 0 on success, 1 on blocked or rejected validation, unsuccessful mutation (including rollback), or runtime error, and 2 on invalid arguments. Completed results remain on stdout. On macOS and Windows, device_id must explicitly select scope:all or (macOS only) scope:product:NAME. Read a behavior-only managed configuration model and ask the running manager to resolve its private input and platform-owned output, validate it again, persist an immutable manager-owned revision, and activate only that configuration. A new configuration requires --name. Updating a configuration requires both its opaque --id and its current --revision to prevent overwriting a concurrent change. The operation succeeds only after its KMonad process is started, isolated as configured, and passes the manager ownership and health check.",
		Arguments: []cliArgumentHelp{
			{Name: "MODEL_FILE", Description: "Use - for standard input. JSON file containing a managed configuration model with device_id and behavior."},
			{Name: "NAME", Description: "Display name for a new managed configuration; required when --id is absent."},
			{Name: "CONFIGURATION_ID", Description: "Opaque managed configuration ID to update; used with --id."},
			{Name: "REVISION", Description: "Current positive revision required when updating; used with --revision."},
		},
		Options: []cliOptionHelp{
			jsonOptionHelp,
			{Syntax: "--name NAME", Description: "Set a new configuration's display name, or rename an existing configuration."},
			{Syntax: "--id CONFIGURATION_ID", Description: "Update this existing managed configuration."},
			{Syntax: "--revision REVISION", Description: "Require this current revision for an update; the manager rejects stale revisions."},
			{Syntax: "--idempotency-key KEY", Description: "Use the same opaque key (1–128 bytes) to recover a lost mutation response across manager restarts; a different request with this key fails."},
		},
		JSONOutput: "Returns an operation object. Its resource ID is the new configuration ID for a create, and configuration_revision is the revision to use for its next update. The operation contains state, reason_code, reason, and the final validation result. A supplied idempotency key replays the same operation; errors are structured JSON on standard error.",
		Examples: []string{
			"kmonad-device-manager apply laptop.json --name 'Laptop keyboard' --json",
			"kmonad-device-manager apply laptop.json --id cfg_0123 --revision 1 --json",
			"kmonad-device-manager apply laptop.json --name 'Laptop keyboard' --idempotency-key import-2026-09-24 --json",
		},
	},
	{
		Name:        "config",
		Invocation:  "kmonad-device-manager config { list | read EXTERNAL_CONFIGURATION_ID CONTENT_REVISION | export CONFIGURATION_ID manager_rendered_kbd | create MODEL_FILE --name NAME | update CONFIGURATION_ID REVISION MODEL_FILE [--name NAME] | enable CONFIGURATION_ID REVISION | disable CONFIGURATION_ID REVISION | delete CONFIGURATION_ID REVISION | adopt EXTERNAL_CONFIGURATION_ID CONTENT_REVISION [--name NAME] } [--idempotency-key KEY] [--json]",
		Summary:     "List or manage configurations while preserving external files as read-only.",
		Description: "Exit 0 on success, 1 on blocked or rejected validation, unsuccessful mutation (including rollback), or runtime error, and 2 on invalid arguments. Completed results remain on stdout. On macOS and Windows, device_id must explicitly select scope:all or (macOS only) scope:product:NAME. list inventories manager-owned and external configurations without exposing platform paths. Text output from config list includes enabled state, desired and active revisions, and the external content revision when available. read returns only external UTF-8 source text when its content_revision still matches; export returns a manager-rendered, device-bound KMonad artifact for a managed revision, never a portable profile. Both use the same-user API and do not change supervision. External .kbd files remain read-only unless adopt can losslessly represent their native input configuration. Adoption rejects a stale content revision and never rewrites the source file, requires its bytes to remain unchanged until activation, and hands supervision to a newly persisted managed configuration only after validation. create and update use the transactional apply pipeline, including fresh validation and rollback after failed activation. enable retains the configuration for automatic reconnect recovery; disable stops only its KMonad process while retaining its immutable revision; delete stops it and removes its manager-owned revisions. Updates and lifecycle changes require the current revision, returned as configuration_revision by the prior operation. A manager-owned revision changed outside the manager is shown as failed and cannot be silently overwritten.",
		Arguments: []cliArgumentHelp{
			{Name: "MODEL_FILE", Description: "Use - for standard input. JSON file containing a managed configuration model with device_id and behavior; used by create and update."},
			{Name: "NAME", Description: "Display name required by create and optional on update."},
			{Name: "CONFIGURATION_ID", Description: "Opaque managed configuration ID returned by create; required by update, enable, disable, and delete."},
			{Name: "EXTERNAL_CONFIGURATION_ID", Description: "Opaque external configuration ID from list; required by adopt."},
			{Name: "CONTENT_REVISION", Description: "Positive content_revision token from list required by read and adopt; rejects changed external source."},
			{Name: "manager_rendered_kbd", Description: "Only supported export format; the result is bound to this manager and its selected keyboard."},
			{Name: "REVISION", Description: "Current positive configuration revision required by update, enable, disable, and delete."},
		},
		Options: []cliOptionHelp{
			jsonOptionHelp,
			{Syntax: "--name NAME", Description: "Required by create and optional on update or adopt; sets the managed display name."},
			{Syntax: "--idempotency-key KEY", Description: "For create, update, enable, disable, delete, or adopt: reuse the same opaque key (1–128 bytes) to recover the original operation after a lost response or manager restart."},
		},
		JSONOutput: "list returns a configurations array including external content_revision, ownership, desired and active revisions, runtime state, and last_operation. read returns configuration_id, ownership, content_revision, sha256 digest, and UTF-8 content. export returns configuration_id, revision, format, digest, and manager-rendered content. Mutations return an operation with state, reason_code, reason, resource, and configuration_revision. A supplied idempotency key replays that operation; errors are JSON objects on standard error.",
		Examples: []string{
			"kmonad-device-manager config list --json",
			"kmonad-device-manager config read cfg_external 12345 --json",
			"kmonad-device-manager config export cfg_managed manager_rendered_kbd --json",
			"kmonad-device-manager config adopt cfg_0123 12345 --name 'Imported keyboard' --json",
			"kmonad-device-manager config create laptop.json --name 'Laptop keyboard' --json",
			"kmonad-device-manager config update cfg_0123 1 laptop.json --json",
			"kmonad-device-manager config disable cfg_0123 2 --json",
			"kmonad-device-manager config delete cfg_0123 3 --json",
			"kmonad-device-manager config create laptop.json --name 'Laptop keyboard' --idempotency-key create-laptop-1 --json",
		},
	},
	{
		Name:        "completion",
		Invocation:  "kmonad-device-manager --completion SHELL [--json]",
		Summary:     "Print an embedded shell-completion definition.",
		Description: "Return the completion definition embedded in this exact executable, allowing completions to match the installed version without locating repository files.",
		Arguments: []cliArgumentHelp{{
			Name:        "SHELL",
			Description: "Required completion target: bash, zsh, or fish.",
		}},
		Options:    []cliOptionHelp{jsonOptionHelp},
		JSONOutput: "Returns shell and completion fields. The completion field contains the full definition as a JSON string.",
		Examples: []string{
			"source <(kmonad-device-manager --completion bash)",
			"kmonad-device-manager --completion fish --json",
		},
	},
	{
		Name:        "version",
		Invocation:  "kmonad-device-manager --version [--json]",
		Summary:     "Show the installed manager version.",
		Description: "Print the version injected at build time. Development builds that did not receive a release version report dev.",
		Options:     []cliOptionHelp{jsonOptionHelp},
		JSONOutput:  "Returns program and version fields.",
		Examples: []string{
			"kmonad-device-manager --version",
			"kmonad-device-manager --version --json",
		},
	},
	{
		Name:        "help",
		Invocation:  "kmonad-device-manager {-h|--help} [--json]",
		Summary:     "Show the complete command index and option reference.",
		Description: "Describe every public manager invocation, argument, option, output contract, and example. The command reference is also maintained in the man page and GitHub Wiki.",
		Options: []cliOptionHelp{
			{Syntax: "-h, --help", Description: "Select the help command."},
			jsonOptionHelp,
		},
		JSONOutput: "Returns the command reference as structured metadata with usage, commands, arguments, options, output descriptions, examples, and exit statuses.",
		Examples: []string{
			"kmonad-device-manager --help",
			"kmonad-device-manager --help --json",
		},
	},
})

func parseCLIInvocation(arguments []string) (cliInvocation, error) {
	invocation := cliInvocation{args: make([]string, 0, len(arguments))}
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		switch argument {
		case "--json":
			if invocation.jsonOutput {
				return cliInvocation{}, fmt.Errorf("--json may only be specified once")
			}
			invocation.jsonOutput = true
		case "--status=json":
			return cliInvocation{}, fmt.Errorf("--status=json was removed; use --status --json")
		case "--idempotency-key":
			if invocation.idempotencyKey != "" || index+1 >= len(arguments) || len(arguments[index+1]) == 0 || len(arguments[index+1]) > maxIdempotencyKeyBytes {
				return cliInvocation{}, fmt.Errorf("--idempotency-key requires one non-empty value of at most 128 bytes")
			}
			index++
			invocation.idempotencyKey = arguments[index]
		default:
			invocation.args = append(invocation.args, argument)
		}
	}
	return invocation, nil
}

func commandUsage(commands []cliCommandHelp) []string {
	usage := make([]string, len(commands))
	for i, c := range commands {
		usage[i] = c.Invocation
	}
	return usage
}

func helpDocument() cliHelpDocument {
	return cliHelpDocument{
		Program:  "kmonad-device-manager",
		Summary:  "Supervise one KMonad process per connected configured keyboard.",
		Usage:    commandUsage(commandHelp),
		Commands: commandHelp,
		ExitStatus: []cliOptionHelp{
			{Syntax: "0", Description: "The command succeeded; for doctor, no required check failed."},
			{Syntax: "1", Description: "A runtime, dependency, setup, lock, or status-reading operation failed."},
			{Syntax: "2", Description: "Command-line arguments or manager settings are invalid."},
			{Syntax: "3", Description: "A status or ps query found that the manager is not running."},
			{Syntax: "127", Description: "Service mode could not find the configured KMonad executable."},
		},
		FurtherHelp: "See man kmonad-device-manager and https://github.com/lukelex/kmonad-device-manager/wiki/Command-Reference.",
	}
}

func writeHelp(writer io.Writer, jsonOutput bool) error {
	return renderHelp(writer, jsonOutput, helpDocument())
}

func renderHelp(writer io.Writer, jsonOutput bool, document cliHelpDocument) error {
	if jsonOutput {
		encoder := json.NewEncoder(writer)
		encoder.SetIndent("", "  ")
		return encoder.Encode(document)
	}

	fmt.Fprintf(writer, "%s - %s\n\n", document.Program, document.Summary)
	fmt.Fprintln(writer, "USAGE")
	for _, usage := range document.Usage {
		fmt.Fprintf(writer, "  %s\n", usage)
	}
	fmt.Fprintln(writer, "\nCOMMAND INDEX")
	for _, command := range document.Commands {
		fmt.Fprintf(writer, "  %-12s %s\n", command.Name, command.Summary)
	}
	fmt.Fprintln(writer, "\nCOMMAND DETAILS")
	for _, command := range document.Commands {
		fmt.Fprintf(writer, "\n%s\n  Usage: %s\n\n  %s\n", strings.ToUpper(command.Name), command.Invocation, command.Description)
		if len(command.Arguments) > 0 {
			fmt.Fprintln(writer, "\n  Arguments:")
			for _, argument := range command.Arguments {
				fmt.Fprintf(writer, "    %-18s %s\n", argument.Name, argument.Description)
			}
		}
		fmt.Fprintln(writer, "\n  Options:")
		for _, option := range command.Options {
			fmt.Fprintf(writer, "    %-18s %s\n", option.Syntax, option.Description)
		}
		fmt.Fprintf(writer, "\n  JSON output:\n    %s\n", command.JSONOutput)
		fmt.Fprintln(writer, "\n  Examples:")
		for _, example := range command.Examples {
			fmt.Fprintf(writer, "    %s\n", example)
		}
	}
	fmt.Fprintln(writer, "\nEXIT STATUS")
	for _, status := range document.ExitStatus {
		fmt.Fprintf(writer, "  %-4s %s\n", status.Syntax, status.Description)
	}
	fmt.Fprintf(writer, "\n%s\n", document.FurtherHelp)
	return nil
}

var version = "dev"

func writeVersion(writer io.Writer, jsonOutput bool) error {
	return writeVersionFor(writer, jsonOutput, version)
}

func writeVersionFor(writer io.Writer, jsonOutput bool, buildVersion string) error {
	if jsonOutput {
		return json.NewEncoder(writer).Encode(map[string]string{
			"program": "kmonad-device-manager",
			"version": buildVersion,
		})
	}
	_, err := fmt.Fprintf(writer, "kmonad-device-manager %s\n", buildVersion)
	return err
}

func writeCompletion(writer io.Writer, shell, definition string, jsonOutput bool) error {
	if jsonOutput {
		return json.NewEncoder(writer).Encode(map[string]string{
			"shell":      shell,
			"completion": definition,
		})
	}
	_, err := fmt.Fprint(writer, definition)
	return err
}

func writeCLIError(writer io.Writer, jsonOutput bool, code, message string) {
	if jsonOutput {
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"error": map[string]string{
				"code":    code,
				"message": message,
			},
		})
		return
	}
	fmt.Fprintf(writer, "kmonad-device-manager: %s\n", message)
}
