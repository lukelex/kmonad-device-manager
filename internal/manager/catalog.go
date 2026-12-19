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

func init() {
	commandHelp = append(commandHelp, describe("contextual help", "help COMMAND [ACTION]", "Show focused help. COMMAND [ACTION] --help is equivalent.", "Returns the matching command metadata and exit statuses.", "help config update", "COMMAND", "Command or resource name.", "ACTION", "Optional action within the resource."))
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
func init() {
	for _, alias := range resourceAliases {
		target := strings.Fields(alias.target)
		for _, c := range commandHelp {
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
			c.Generated = true
			examples := []string{}
			for _, e := range c.Examples {
				if strings.HasPrefix(e, old) {
					examples = append(examples, strings.Replace(e, old, replacement, 1))
				}
			}
			c.Examples = examples
			commandHelp = append(commandHelp, c)
			break
		}
	}
}

func init() {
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
		commandHelp = append(commandHelp, describe("config "+action, syntax, "Use a named revision for config "+action+". The positional revision remains accepted. Stale revisions fail without overwriting changes.", output, example, fields...))
	}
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
