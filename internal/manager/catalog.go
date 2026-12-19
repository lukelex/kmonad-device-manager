package manager

import (
	"os"
	"strings"
)

// Additional commands use the same definitions for contextual help, the
// reference generator and completion assets.
func describe(name, syntax, description, output, example string, fields ...string) cliCommandHelp {
	const prefix = "kmonad-device-manager "
	c := cliCommandHelp{Generated: true, Name: name, Invocation: prefix + syntax + " [--json]", Summary: strings.SplitN(description, ". ", 2)[0], Description: description + " Exit 0 on success, 1 on runtime failure, 2 for invalid arguments.", JSONOutput: output + " Errors use a JSON error object on stderr.", Examples: []string{prefix + example + " --json"}, Options: []cliOptionHelp{jsonOptionHelp}}
	for i := 0; i < len(fields); i += 2 {
		if strings.HasPrefix(fields[i], "-") {
			c.Options = append(c.Options, cliOptionHelp{fields[i], fields[i+1]})
		} else {
			c.Arguments = append(c.Arguments, cliArgumentHelp{fields[i], fields[i+1]})
		}
	}
	return c
}

func contextualHelp(args []string, jsonOutput bool) int {
	doc := helpDocument()
	if len(args) > 0 {
		topic := strings.Join(args, " ")
		doc.Commands = nil
		for _, c := range commandHelp {
			if c.Name == topic || strings.HasPrefix(c.Name, topic+" ") {
				doc.Commands = append(doc.Commands, c)
				continue
			}
			if len(args) == 2 && c.Name == args[0] {
				before, rest, ok := strings.Cut(c.Invocation, "{ ")
				if !ok {
					if strings.HasPrefix(c.Invocation, "kmonad-device-manager "+topic+" ") {
						doc.Commands = append(doc.Commands, c)
					}
					continue
				}
				actions, tail, _ := strings.Cut(rest, " }")
				for _, action := range strings.Split(actions, " | ") {
					if strings.Fields(action)[0] == args[1] {
						c.Invocation = before + action + tail
						c = focusAction(c)
						doc.Commands = append(doc.Commands, c)
					}
				}
			}
		}
		if len(doc.Commands) == 0 {
			return usageFailure(jsonOutput, "unknown help topic: "+topic)
		}
		doc.Usage = commandUsage(doc.Commands)
	}
	if err := renderHelp(os.Stdout, jsonOutput, doc); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "output_failed", err.Error())
		return 1
	}
	return 0
}

func usageFailure(jsonOutput bool, message string) int {
	writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", message)
	return 2
}

// Aliases share parsers, so both spellings enforce identical validation and
// platform checks. Only literal command words are expanded.
var resourceAliases = []struct{ name, target string }{
	{"doctor", "--doctor"}, {"status", "--status"}, {"version", "--version"}, {"completion", "--completion"},
	{"device list", "devices"}, {"device identify", "identify start"}, {"device scan", "inputscan get"}, {"device probe", "inputscan probe"}, {"config validate", "validate"},
}

func expandResource(args []string) []string {
	for _, alias := range resourceAliases {
		n := len(strings.Fields(alias.name))
		if len(args) >= n && strings.Join(args[:n], " ") == alias.name {
			return append(strings.Fields(alias.target), args[n:]...)
		}
	}
	return args
}

func positionalRevision(args []string) []string {
	if len(args) < 4 {
		return args
	}
	switch args[0] {
	case "update":
		if len(args) >= 5 && args[3] == "--revision" {
			return append([]string{args[0], args[1], args[4], args[2]}, args[5:]...)
		}
	case "enable", "disable", "delete", "read", "adopt":
		if args[2] == "--revision" {
			return append([]string{args[0], args[1], args[3]}, args[4:]...)
		}
	}
	return args
}

func buildCatalog(commands []cliCommandHelp) []cliCommandHelp {
	commands = append(commands, describe("contextual help", "help COMMAND [ACTION]", "Show focused help. COMMAND [ACTION] --help is equivalent.", "Returns the matching command metadata and exit statuses.", "help config update", "COMMAND", "Command or resource name.", "ACTION", "Optional action within the resource."))
	for _, alias := range resourceAliases {
		target := strings.Fields(alias.target)
		for _, c := range commands {
			if c.Name != strings.TrimPrefix(target[0], "--") {
				continue
			}
			old := "kmonad-device-manager " + alias.target
			replacement := "kmonad-device-manager " + alias.name
			if len(target) == 2 {
				actions := strings.Split(strings.Split(c.Invocation, "{ ")[1], " }")[0]
				for _, part := range strings.Split(actions, " | ") {
					if strings.HasPrefix(part, target[1]+" ") {
						c.Invocation = old + strings.TrimPrefix(part, target[1]) + " [--json]"
					}
				}
			}
			c.Invocation = strings.Replace(c.Invocation, old, replacement, 1)
			c.Name = alias.name
			if len(target) == 1 && strings.HasPrefix(alias.target, "--") {
				c.Name += " alias"
			}
			if len(target) == 2 {
				c = focusAction(c)
			}
			c.Generated = true
			examples := []string{}
			for _, e := range c.Examples {
				if strings.HasPrefix(e, old) {
					examples = append(examples, strings.Replace(e, old, replacement, 1))
				}
			}
			c.Examples = examples
			commands = append(commands, c)
			break
		}
	}
	for _, action := range []string{"update", "enable", "disable", "delete", "read", "adopt"} {
		syntax := "config " + action + " CONFIGURATION_ID"
		example := "config " + action + " cfg_123"
		fields := []string{"CONFIGURATION_ID", "Opaque configuration ID from config list."}
		rev := "Current positive desired revision from config list."
		if action == "update" {
			syntax += " MODEL_FILE"
			example += " model.json"
			fields = append(fields, "MODEL_FILE", "Managed JSON model or - for standard input.")
		}
		if action == "read" || action == "adopt" {
			rev = "Positive external content revision from config list."
		}
		syntax += " --revision REVISION"
		example += " --revision 3"
		fields = append(fields, "--revision REVISION", rev)
		if action == "update" || action == "adopt" {
			syntax += " [--name NAME]"
			fields = append(fields, "--name NAME", "Optional managed display name.")
		}
		output := "Returns operation including state and configuration_revision."
		if action != "read" {
			syntax += " [--idempotency-key KEY]"
			fields = append(fields, "--idempotency-key KEY", "Stable retry key of 1–128 bytes.")
		} else {
			output = "Returns external content, digest and content_revision."
		}
		commands = append(commands, describe("config "+action, syntax, "Use a named revision for config "+action+". The positional revision remains accepted. Stale revisions fail without overwriting changes.", output, example, fields...))
	}
	commands = append(commands, describe("events subscribe", "events subscribe --cursor CURSOR", "Resume after the snapshot or event cursor instead of supplying --after and --server. On manager.resync_required fetch a fresh snapshot.", "Emits one JSON event per line with cursor. Resynchronization exits 0.", "events subscribe --cursor AQAAAAAAAAAqc3J2XzAxMjM", "--cursor CURSOR", "Opaque snapshot event_cursor.cursor or event cursor; cannot be combined with other cursor options."))
	commands = append(commands, describe("config history", "config history CONFIGURATION_ID", "Inspect the current model and up to 32 previous committed models, newest first. Activated indicates health confirmation. Lifecycle-only changes do not create models.", "Returns the current desired revision and revisions with revision, activated and model_digest.", "config history cfg_123", "CONFIGURATION_ID", "Managed ID from config list."))
	commands = append(commands, describe("config rollback", "config rollback CONFIGURATION_ID --to TARGET --revision REVISION [--idempotency-key KEY]", "Restore a prior managed model as a new revision, preserving name and enablement. Revalidate it and confirm activation when enabled. Rejection or automatic rollback exits 1.", "Returns operation with state, validation and configuration_revision.", "config rollback cfg_123 --to 1 --revision 4", "CONFIGURATION_ID", "Managed ID from config list.", "--to TARGET", "Positive prior model revision from history.", "--revision REVISION", "Current desired revision.", "--idempotency-key KEY", "Stable retry key of 1–128 bytes."))
	commands = append(commands,
		describe("operation list", "operation list", "List retained operations in update order.", "Returns operations.", "operation list"),
		describe("operation get", "operation get OPERATION_ID", "Inspect a retained operation.", "Returns operation with state and reason.", "operation get op_123", "OPERATION_ID", "ID from a start response or operation list."),
		describe("operation cancel", "operation cancel OPERATION_ID", "Cancel an active identification or input probe. Durable mutations cannot be cancelled.", "Returns the cancelled operation.", "operation cancel op_123", "OPERATION_ID", "ID of an active observation."))
	commands = append(commands, describe("operation wait", "operation wait OPERATION_ID [--timeout SECONDS]", "Wait for a terminal result without cancelling on timeout. Failed, rejected, cancelled, rolled back or timed out waits exit 1.", "Returns the terminal operation on stdout.", "operation wait op_123 --timeout 15", "OPERATION_ID", "Retained operation ID.", "--timeout SECONDS", "Wait 1–3600 seconds (default 30)."))
	for i, c := range commands {
		if c.Name != "device identify" && c.Name != "device probe" {
			continue
		}
		c.Invocation = strings.Replace(c.Invocation, " [--json]", " [--wait] [--json]", 1)
		c.Options = append(c.Options, cliOptionHelp{"--wait", "Wait up to 35 seconds for completion; unsuccessful completion exits 1. Put this option last before --json."})
		c.Examples = append(c.Examples, strings.TrimSuffix(c.Examples[0], " --json")+" --wait --json")
		commands[i] = c
	}
	commands = append(commands,
		describe("device get", "device get DEVICE_ID", "Inspect one keyboard through the running manager.", "Returns device with identity, availability and mappings.", "device get dev_123", "DEVICE_ID", "Opaque ID from device list."),
		describe("config get", "config get CONFIGURATION_ID", "Inspect one external or managed configuration.", "Returns configuration with runtime and revisions.", "config get cfg_123", "CONFIGURATION_ID", "Opaque ID from config list."))
	commands = append(commands, describe("config model", "config model CONFIGURATION_ID", "Read the editable managed model. Without --json the output is directly usable as MODEL_FILE.", "Returns configuration_id, revision and model containing device_id and behavior.", "config model cfg_123", "CONFIGURATION_ID", "Managed ID from config list."))
	commands = append(commands, describe("config diff", "config diff CONFIGURATION_ID MODEL_FILE", "Compare the submitted device and behavior with an intact managed model without applying or validating. An empty change list means identical models.", "Returns revision and changes, each with field, before and after.", "config diff cfg_123 edited.json", "CONFIGURATION_ID", "Managed ID from config list.", "MODEL_FILE", "JSON model file or - for standard input."))
	commands = append(commands, describe("watch", "watch", "Follow manager state until interrupted. Start with an authoritative snapshot and replace it after gaps or reconnects. Connection failures retry with bounded backoff.", "JSON Lines: each record contains either snapshot or event. Replace local state on snapshot. Interrupt exits 0.", "watch"))
	return commands
}

func focusAction(c cliCommandHelp) cliCommandHelp {
	args, options := c.Arguments, c.Options
	c.Arguments = nil
	c.Options = nil
	for _, a := range args {
		if strings.Contains(c.Invocation, a.Name) {
			c.Arguments = append(c.Arguments, a)
		}
	}
	for _, o := range options {
		if strings.Contains(c.Invocation, strings.Fields(o.Syntax)[0]) {
			c.Options = append(c.Options, o)
		}
	}
	return c
}
