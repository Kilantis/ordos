package ordoscli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
)

var commandGroups = map[string]string{
	"role":                  "Manage roles and their permissions.",
	"permission":            "Inspect the permission catalog.",
	"iam-binding":           "Manage principal role assignments.",
	"federation":            "Manage incoming identity federations.",
	"federation attribute":  "Manage federation attribute mappings.",
	"federation subject":    "Set federation subject mappings.",
	"entries":               "Manage element tracking entries.",
	"memory":                "Manage global memory and what elements changed in it.",
	"knowledge":             "Manage knowledge entries.",
	"contexts":              "Find what the elements' runs changed in memory and files.",
	"index":                 "Inspect and rebuild the search index.",
	"signing-keys workload": "Manage workload identity signing keys.",
	"profile":               "Manage saved server connections.",
	"secrets":               "Manage secrets used by workflows.",
	"parameters":            "Manage the project's non-secret parameters, which workflows read.",
	"audit":                 "List who called the API and with what result.",
	"signing-keys":          "Manage the project's signing keys.",
	"registry":              "Manage container registry credentials.",
	"password":              "Prepare password hashes.",
	"auth":                  "Obtain access tokens for service accounts.",
	"user":                  "Manage users and their roles.",
	"service-account":       "Manage service accounts and their keys.",
	"service-account key":   "Manage public keys for a service account.",
	"definitions":           "Draft, validate and publish definitions, read and export published versions.",
	"workflow":              "Manage workflows and their execution.",
	"trigger":               "Manage trigger definitions.",
	"files":                 "Manage global files and what elements changed in them.",
	"knowledge files":       "Manage the files of knowledge entries.",
	"run":                   "Start, inspect and control workflow runs.",
	"trial":                 "Try drafts before publishing them.",
	"step":                  "Control individual steps in a run.",
	"project":               "Check the ordos installation.",
	"trigger-calls":         "Inspect received trigger calls.",
	"settings":              "Read and update runtime settings.",
	"config":                "Export and synchronize the project's configuration as files.",
}

func (c *client) findGroup(args []string) (string, []string) {
	for n := len(args); n > 0; n-- {
		name := strings.Join(args[:n], " ")
		if slices.ContainsFunc(commands, func(command command) bool {
			return c.offers(command) && strings.HasPrefix(command.name, name+" ")
		}) {
			return name, args[n:]
		}
	}
	return "", nil
}

func groupHelp(name string, args []string, c *client, out, bad io.Writer) error {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	quiet(flags)
	c.declare(flags)
	left, err := parseFlags(flags, args)
	if errors.Is(err, flag.ErrHelp) || (err == nil && len(left) == 0) {
		return writeGroupUsage(out, name, c)
	}
	if err == nil {
		err = fmt.Errorf("unknown command %q; run ordos %s --help for available commands", cut(strings.Join(left, " ")), name)
	}
	_ = writeGroupUsage(bad, name, c)
	return err
}

func writeUsage(out io.Writer, c *client) error {
	return writeGroupUsage(out, "", c)
}

func writeGroupUsage(out io.Writer, name string, c *client) error {
	var text strings.Builder
	path, summary := "ordos", "Operate a workflow orchestrator."
	if name != "" {
		path += " " + name
		summary = commandGroups[name]
	}
	fmt.Fprintf(&text, "%s\n\nusage: %s <command> [flags]\n", summary, path)
	writeSubcommands(&text, name, c)
	flags := flag.NewFlagSet(path, flag.ContinueOnError)
	(&client{jobToken: c.jobToken}).declare(flags)
	writeFlags(&text, flags)
	if name == "" && c.jobToken != nil {
		text.WriteString("\nThe job acts with the roles its definition declares.\n")
	} else if name == "" {
		fmt.Fprintf(&text, "\nEnvironment:\n  %s supplies a bearer token.\n  %s, %s and %s provide defaults for --server, --credentials and --ca.\n", tokenEnv, serverEnv, credentialsEnv, caFileEnv)
	}
	fmt.Fprintf(&text, "\nRun '%s <command> --help' for command details.\n", path)
	_, err := io.WriteString(out, text.String())
	return err
}

func writeCommandUsage(out io.Writer, p *parser) error {
	var text strings.Builder
	if p.command != nil {
		fmt.Fprintf(&text, "%s\n\n", p.command.summary)
	}
	fmt.Fprintf(&text, "usage: %s\n", p.usage)
	if p.command != nil {
		writeSubcommands(&text, p.command.name, p.client)
	}
	writeFlags(&text, p.flags)
	_, err := io.WriteString(out, text.String())
	return err
}

// Only immediate children appear at each level; dispatch still uses commands.
func writeSubcommands(out *strings.Builder, parent string, c *client) {
	prefix := ""
	if parent != "" {
		prefix = parent + " "
	}
	seen := map[string]bool{}
	rows := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, command := range commands {
		rest, ok := strings.CutPrefix(command.name, prefix)
		if !ok || !c.offers(command) {
			continue
		}
		name, _, nested := strings.Cut(rest, " ")
		if seen[name] {
			continue
		}
		if len(seen) == 0 {
			fmt.Fprintln(rows, "\nCommands:")
		}
		seen[name] = true
		summary := command.summary
		if nested {
			summary = commandGroups[prefix+name]
		}
		fmt.Fprintf(rows, "  %s\t%s\n", name, summary)
	}
	rows.Flush()
}

func writeFlags(out *strings.Builder, flags *flag.FlagSet) {
	fmt.Fprintln(out, "\nFlags:")
	rows := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	flags.VisitAll(func(option *flag.Flag) {
		if option.Name == "p" {
			return // Display the profile alias with its long name.
		}
		name, explanation := flag.UnquoteUsage(option)
		label := "--" + option.Name
		if option.Name == "profile" {
			label = "-p, " + label
		}
		if name == "string" || name == "value" {
			name = strings.ReplaceAll(option.Name, "-", "_")
		}
		if name != "" {
			label += " " + strings.ToUpper(name)
		}
		if option.DefValue != "" && option.DefValue != "false" && option.DefValue != "0" {
			explanation += " (default: " + option.DefValue + ")"
		}
		fmt.Fprintf(rows, "  %s\t%s\n", label, explanation)
	})
	fmt.Fprintln(rows, "  -h, --help\tShow help for this command.")
	rows.Flush()
}
