// Package ordoscli is the ordos command: a client of the standard API whose
// commands map to its routes. People and service accounts run it as ordos, and
// jobs through their worker, with their own roles.
//
// ORDOS_TOKEN supplies the bearer credential and ORDOS_SERVER the server address,
// which --server can override. Tokens are not flags because command arguments
// can appear in shell history and process listings. Error presentation uses
// stable API codes rather than matching message text. Results go to stdout;
// failures go to stderr and produce a nonzero exit status.
package ordoscli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/cli"
	files "code.kilantis.com/ordos/internal/objects/cli"
)

// Server address and bearer credential environment variables.
const (
	serverEnv      = "ORDOS_SERVER"
	tokenEnv       = "ORDOS_TOKEN"
	credentialsEnv = "ORDOS_CREDENTIALS"
	// caFileEnv names a CA file trusted in addition to the system store, for a
	// server certificate a generated root signs. Explicit --ca or this
	// variable take precedence; a named profile's saved CA applies only when
	// neither is given.
	caFileEnv = "ORDOS_CA_FILE"
)

// Main runs the command of a person or a service account, with the connection
// of its environment, options and profiles. It returns the exit status.
func Main(version string, args []string) int {
	return finish(context.Background(), &client{server: os.Getenv(serverEnv), token: os.Getenv(tokenEnv), credentials: os.Getenv(credentialsEnv), ca: os.Getenv(caFileEnv), web: newWeb(nil)}, version, args)
}

// Job is the connection of a running job.
type Job struct {
	Server    string
	Transport http.RoundTripper
	// Token returns a valid job token, renewed as needed.
	Token func(context.Context) (string, error)
}

// Main runs a command as the job. The options that choose a server or an
// identity do not exist there.
func (j Job) Main(ctx context.Context, version string, args []string) int {
	return finish(ctx, &client{server: j.Server, jobToken: j.Token, web: newWeb(j.Transport)}, version, args)
}

func newWeb(transport http.RoundTripper) *http.Client {
	return &http.Client{Timeout: 2 * time.Minute, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func finish(ctx context.Context, c *client, version string, args []string) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Println("ordos " + version)
		return 0
	}
	if err := run(ctx, c, args, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "ordos: "+showRefusal(err))
		return 1
	}
	return 0
}

// run dispatches the requested command. Successful output goes to out and
// syntax-error usage to bad, keeping redirected stdout free of diagnostics.
func run(ctx context.Context, c *client, args []string, out, bad io.Writer) error {
	global := flag.NewFlagSet("ordos", flag.ContinueOnError)
	// Handle usage ourselves: explicit help belongs on stdout, while usage for
	// a syntax error belongs on stderr. main prints the error exactly once.
	quiet(global)
	c.declare(global)
	if err := global.Parse(args); err != nil {
		// Explicit help is a successful command.
		if errors.Is(err, flag.ErrHelp) {
			return writeUsage(out, c)
		}
		// Preserve the parse error even if writing its usage also fails.
		_ = writeUsage(bad, c)
		return err
	}
	named := global.Args()
	if len(named) == 0 {
		return writeUsage(out, c)
	}
	command, left := c.find(named)
	if command == nil {
		if group, rest := c.findGroup(named); group != "" {
			return groupHelp(group, rest, c, out, bad)
		}
		return fmt.Errorf("unknown command %q; run ordos --help for available commands",
			cut(strings.Join(named, " ")))
	}
	p := &parser{
		flags:   flag.NewFlagSet(command.name, flag.ContinueOnError),
		usage:   command.usage,
		command: command,
		client:  c,
		args:    left,
	}
	quiet(p.flags)
	c.declare(p.flags)
	if err := command.call(ctx, c, out, p); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return writeCommandUsage(out, p)
		}
		var refused *api.Failure
		if c.profile != "" && c.credentials == "" && c.refreshToken == "" && c.token == "" &&
			errors.As(err, &refused) && refused.ErrorCode == api.Forbidden {
			withHint := *refused
			withHint.Message = fmt.Sprintf("%s; profile %q is not logged in; run ordos login -p %s", refused.Message, c.profile, c.profile)
			return &withHint
		}
		// Usage helps syntax errors, not connection failures or API refusals.
		var wrong *mistyped
		if errors.As(err, &wrong) {
			_ = writeCommandUsage(bad, p)
		}
		return err
	}
	return nil
}

// quiet suppresses automatic output so the caller reports each error once.
func quiet(flags *flag.FlagSet) {
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
}

// command associates a subcommand name and usage with its handler.
type command struct {
	name    string
	summary string
	usage   string
	call    func(ctx context.Context, c *client, out io.Writer, p *parser) error
	// connects marks the commands that manage connections, which a job has
	// no use for.
	connects bool
}

// commands defines dispatch and help order.
var commands = []command{
	{name: "login", summary: "Sign in through the browser and save a user session in a profile.", usage: "ordos login [-p NAME] [--server URL] [--ca FILE] [--fetch-ca] [--ignore-certificate] [--no-browser]", call: loginUser, connects: true},
	{name: "logout", summary: "Sign out and remove the saved user session from a profile.", usage: "ordos logout [-p NAME] [--local]", call: logoutUser, connects: true},
	{name: "whoami", summary: "Show the identity used for this connection.", usage: "ordos whoami", call: whoAmI},
	{name: "profile list", summary: "List saved connections and their login status.", usage: "ordos profile list", call: profilesList, connects: true},
	{name: "profile use", summary: "Select the default connection profile.", usage: "ordos profile use NAME", call: profilesUse, connects: true},
	{name: "profile add", summary: "Save a server connection, with optional service credentials.", usage: "ordos profile add NAME --server URL [--credentials FILE] [--ca FILE] [--fetch-ca] [--ignore-certificate]", call: profilesAdd, connects: true},
	{name: "profile remove", summary: "Remove a saved connection profile.", usage: "ordos profile remove NAME", call: profilesRemove, connects: true},

	{name: "secrets put", summary: "Store a secret from a file or standard input.", usage: "ordos secrets put <key> --file <file|-> [--etag <etag>]", call: putSecret},
	{name: "secrets list", summary: "List secret keys without revealing their values.", usage: "ordos secrets list [--after <key>] [--limit <n>]", call: vaultCommands{resource: "secrets"}.list},
	{name: "secrets delete", summary: "Delete a stored secret.", usage: "ordos secrets delete <key> [--etag <etag>]", call: deleteSecret},
	{name: "parameters list", summary: "List the project's parameters with a preview of their values.", usage: "ordos parameters list [--name <text>] [--prefix <text>] [--after <name>] [--limit <n>]", call: listParameters},
	{name: "parameters get", summary: "Read a parameter and its value.", usage: "ordos parameters get <name>", call: getParameter},
	{name: "parameters put", summary: "Store a parameter from a file or standard input.", usage: "ordos parameters put <name> --file <file|-> [--etag <etag>]", call: putParameter},
	{name: "parameters delete", summary: "Delete a parameter.", usage: "ordos parameters delete <name> [--etag <etag>]", call: deleteParameter},
	{name: "audit list", summary: "List the recorded requests, newest first.", usage: "ordos audit list [--class reads|writes|refusals] [--principal <principal>] [--operation <id>] [--run <run>] [--job-run <job-run>] [--text <text>] [--from <time>] [--to <time>] [--page-size <n>] [--page-token <token>]", call: listAudit},
	{name: "signing-keys list", summary: "List signing keys.", usage: "ordos signing-keys list [--after <id>] [--limit <n>]", call: vaultCommands{resource: "signingKeys"}.list},
	{name: "signing-keys rotate", summary: "Create a new active signing key.", usage: "ordos signing-keys rotate", call: vaultCommands{resource: "signingKeys"}.rotateKey},
	{name: "signing-keys delete", summary: "Delete a signing key.", usage: "ordos signing-keys delete <id> [--force]", call: vaultCommands{resource: "signingKeys"}.deleteKey},
	{name: "signing-keys workload list", summary: "List workload identity signing keys.", usage: "ordos signing-keys workload list [--after <id>] [--limit <n>]", call: vaultCommands{resource: "workloadKeys"}.list},
	{name: "signing-keys workload rotate", summary: "Create a new active workload identity signing key.", usage: "ordos signing-keys workload rotate", call: vaultCommands{resource: "workloadKeys"}.rotateKey},
	{name: "signing-keys workload delete", summary: "Delete a workload identity signing key.", usage: "ordos signing-keys workload delete <id> [--force]", call: vaultCommands{resource: "workloadKeys"}.deleteKey},

	{name: "role list", summary: "List built-in and custom roles.", usage: "ordos role list", call: listRoles},
	{name: "role show", summary: "Show one role's permissions.", usage: "ordos role show <name>", call: showRole},
	{name: "role create", summary: "Create a custom role.", usage: "ordos role create <name> [--permission <p>]...", call: createRole},
	{name: "role update", summary: "Replace a custom role's permissions.", usage: "ordos role update <name> [--etag <etag>] (--permission <p>... | --clear)", call: updateRole},
	{name: "role delete", summary: "Delete a custom role.", usage: "ordos role delete <name> [--etag <etag>]", call: deleteRole},
	{name: "permission list", summary: "List the permission catalog.", usage: "ordos permission list", call: listPermissions},

	{name: "iam-binding list", summary: "List IAM bindings.", usage: "ordos iam-binding list [--principal-prefix <p>] [--role <r>] [--after <id>] [--limit <n>]", call: listIAMBindings},
	{name: "iam-binding create", summary: "Create an IAM binding for a principal with no existing binding.", usage: "ordos iam-binding create --principal <p> --role <r> (repeatable) [--prefix <p>] [--element-type <t>]", call: createIAMBinding},
	{name: "iam-binding add", summary: "Assign roles to a principal, everywhere or limited to a prefix or an element type.", usage: "ordos iam-binding add <principal> --role <r> (repeatable) [--prefix <p>] [--element-type <t>]", call: addIAMRoles},
	{name: "iam-binding remove", summary: "Withdraw roles from a principal, naming the limits they were assigned with.", usage: "ordos iam-binding remove <principal> --role <r> (repeatable) [--prefix <p>] [--element-type <t>]", call: removeIAMRoles},
	{name: "iam-binding show", summary: "Show one IAM binding.", usage: "ordos iam-binding show <principal>", call: showIAMBinding},
	{name: "iam-binding update", summary: "Replace an IAM binding's roles.", usage: "ordos iam-binding update <principal> --etag <etag> --role <r> (repeatable) [--prefix <p>] [--element-type <t>]", call: updateIAMBinding},
	{name: "iam-binding delete", summary: "Delete an IAM binding.", usage: "ordos iam-binding delete <principal> [--etag <etag>]", call: deleteIAMBinding},

	{name: "federation list", summary: "List incoming federations.", usage: "ordos federation list [--name <text>] [--after <id>] [--limit <n>]", call: listFederations},
	{name: "federation show", summary: "Show one federation.", usage: "ordos federation show <id>", call: showFederation},
	{name: "federation update", summary: "Update a federation's issuer, audiences or trust settings.", usage: "ordos federation update <id> [flags]", call: updateFederation},
	{name: "federation create", summary: "Create an incoming federation.", usage: "ordos federation create <id> --issuer <url> --audience <aud> (repeatable) [--subject <template>] [--discovery-url <url>] [--ca-bundle <file>] [--name <display name>]", call: createFederation},
	{name: "federation delete", summary: "Delete a federation and its grants.", usage: "ordos federation delete <id>", call: deleteFederation},
	{name: "federation enable", summary: "Enable a federation.", usage: "ordos federation enable <id>", call: federationEnable(true)},
	{name: "federation disable", summary: "Disable a federation; authentication through it stops immediately.", usage: "ordos federation disable <id>", call: federationEnable(false)},
	{name: "federation attribute add", summary: "Declare an attribute a binding can require.", usage: "ordos federation attribute add <id> --name <n> --value <template>", call: federationAttribute(true)},
	{name: "federation attribute remove", summary: "Remove an attribute mapping.", usage: "ordos federation attribute remove <id> --name <n>", call: federationAttribute(false)},
	{name: "federation subject set", summary: "Set the template identifying a caller.", usage: "ordos federation subject set <id> --value <template>", call: federationSubjectSet},
	{name: "registry put", summary: "Store credentials for a container registry.", usage: "ordos registry put <host> --username <user> --password-file <file|-> [--etag <etag>]", call: putRegistry},
	{name: "registry list", summary: "List configured container registries.", usage: "ordos registry list [--after <host>] [--limit <n>]", call: listRegistries},
	{name: "registry delete", summary: "Delete credentials for a container registry.", usage: "ordos registry delete <host> [--etag <etag>]", call: deleteRegistry},
	{name: "password hash", summary: "Hash a password read from standard input.", usage: "ordos password hash < password-file", call: hashPassword},
	{name: "auth token", summary: "Exchange service credentials for an access token.", usage: "ordos auth token --credentials <file>", call: serviceAccessToken, connects: true},
	{name: "user create", summary: "Create a user with a password.", usage: "ordos user create <id> --password-file <file> [--name <name>] [--enabled=false]", call: identityCommands{kind: "user", create: true}.save},
	{name: "user set-password", summary: "Set a user password and revoke their sessions.", usage: "ordos user set-password <id> --password-file <file>", call: setUserPassword},
	{name: "user update", summary: "Update a user's name or enabled state.", usage: "ordos user update <id> [--name <name>] [--enabled=false]", call: identityCommands{kind: "user"}.save},
	{name: "user list", summary: "List users.", usage: "ordos user list [--name <text>] [--after <id>] [--limit <n>]", call: identityCommands{kind: "user"}.list},
	{name: "user delete", summary: "Delete a user.", usage: "ordos user delete <id>", call: identityCommands{kind: "user"}.delete},
	{name: "service-account create", summary: "Create a service account without role assignments.", usage: "ordos service-account create <id> [--name <name>] [--enabled=false]", call: identityCommands{kind: "service", create: true}.save},
	{name: "service-account update", summary: "Update a service account's name or enabled state.", usage: "ordos service-account update <id> [--name <name>] [--enabled=false]", call: identityCommands{kind: "service"}.save},
	{name: "service-account list", summary: "List service accounts.", usage: "ordos service-account list [--name <text>] [--after <id>] [--limit <n>]", call: identityCommands{kind: "service"}.list},
	{name: "service-account delete", summary: "Delete a service account.", usage: "ordos service-account delete <id>", call: identityCommands{kind: "service"}.delete},
	{name: "service-account key generate", summary: "Generate a private credential file and register its public key.", usage: "ordos service-account key generate <account> --output <file>", call: generateServiceKey},
	{name: "service-account key register", summary: "Register an existing public key for a service account.", usage: "ordos service-account key register <account> --file <public-key.pem>", call: registerServiceKey},
	{name: "service-account key list", summary: "List a service account's public keys.", usage: "ordos service-account key list <account> [--after <id>] [--limit <n>]", call: listServiceKeys},
	{name: "service-account key delete", summary: "Delete a service account's public key.", usage: "ordos service-account key delete <account> <key-id>", call: deleteServiceKey},
	{name: "apply", summary: "Bring the project to what the documents of a folder or a file declare, and publish the definitions.", usage: "ordos apply <folder|file|-> [--prune[=<prefix>]] [--ignore <path>]... [--env-file <file>] [--dry-run] [--version-name <name>] [--meta <key=value>]... | ordos apply <folder|file|-> --draft [--name <name>] [...]", call: applyDocuments},
	{name: "patch", summary: "Change only the fields that documents declare, and publish the definitions.", usage: "ordos patch <folder|file|-> [--ignore <path>]... [--env-file <file>] [--dry-run] [--draft [--name <name>] | --version-name <name> --meta <key=value>...]", call: patchDocuments},
	{name: "delete", summary: "Delete the objects that documents declare, and publish the definitions.", usage: "ordos delete <folder|file|-> [--ignore <path>]... [--dry-run] [--draft [--name <name>] | --version-name <name> --meta <key=value>...]", call: deleteDocuments},
	{name: "export", summary: "Write the current definitions and the configuration as a folder that ordos apply reads.", usage: "ordos export --output <directory>", call: exportProject},
	{name: "definitions list", summary: "List the definitions drafts, the most recently saved first.", usage: "ordos definitions list", call: listDefinitionsDrafts},
	{name: "definitions create", summary: "Create a draft from the current or another published version.", usage: "ordos definitions create [--name <name>] [--from <version> | --empty]", call: createDefinitionsDraft},
	{name: "definitions read", summary: "Read a draft or a published version.", usage: "ordos definitions read [<draft> | --published | --version <n>]", call: readDefinitionsDraft},
	{name: "definitions rebase", summary: "Bring a draft up to the current version, merging the changes published since it started.", usage: "ordos definitions rebase <draft> [--prefer mine|theirs]", call: rebaseDefinitionsDraft},
	{name: "definitions history", summary: "List published definitions versions, most recent first.", usage: "ordos definitions history [--limit <n>] [--cursor <cursor>]", call: listDefinitionsVersions},
	{name: "definitions restore", summary: "Restore a published version and its assets into a draft.", usage: "ordos definitions restore <version> [--draft <draft>]", call: restoreDefinitionsVersion},
	{name: "definitions export", summary: "Export a draft or published version as a project folder.", usage: "ordos definitions export [--version <n> | --draft <draft>] --output <directory>", call: exportDefinitions},
	{name: "definitions save", summary: "Replace a draft with definitions from a JSON or YAML file.", usage: "ordos definitions save <draft> --file <json-or-yaml-file|->", call: saveDefinitionsDraft},
	{name: "definitions sync", summary: "Apply the definitions of a folder to a draft, without publishing it.", usage: "ordos definitions sync <draft> <folder|file|-> [--prune[=<prefix>]] [--ignore <path>]...", call: syncDefinitions},
	{name: "definitions assemble", summary: "Write the definitions of a folder as one JSON document per object, without contacting a server.", usage: "ordos definitions assemble <folder|file|-> --output <directory>", call: assembleDefinitions},
	{name: "definitions check", summary: "Validate a definitions draft before publishing it.", usage: "ordos definitions check <draft>", call: checkDefinitionsDraft},
	{name: "definitions publish", summary: "Publish a draft to apply its definitions to ordos.", usage: "ordos definitions publish <draft> [--rebase | --as-is] [--version-name <name>] [--meta <key=value>]...", call: publishDefinitionsDraft},
	{name: "definitions delete", summary: "Delete a definitions draft.", usage: "ordos definitions delete <draft> [--etag <etag>]", call: deleteDefinitionsDraft},
	{name: "workflow create", summary: "Add a workflow to a definitions draft.", usage: "ordos workflow create --draft <draft> --file <json-or-yaml-file|->", call: createWorkflow},
	{name: "workflow update", summary: "Update a workflow in a definitions draft.", usage: "ordos workflow update <workflow> --draft <draft> --file <json-or-yaml-file|->", call: updateWorkflow},
	{name: "workflow delete", summary: "Remove a workflow from a definitions draft.", usage: "ordos workflow delete <workflow> --draft <draft>", call: deleteWorkflow},
	{name: "workflow list", summary: "List published workflows.", usage: "ordos workflow list [--limit <n>] [--cursor <cursor>]", call: listWorkflowDefinitions},
	{name: "workflow read", summary: "Read a published workflow definition.", usage: "ordos workflow read <workflow>", call: readWorkflowDefinition},
	{name: "trigger create", summary: "Add a trigger to a definitions draft.", usage: "ordos trigger create --draft <draft> --file <json-or-yaml-file|->", call: createTrigger},
	{name: "trigger update", summary: "Update a trigger in a definitions draft.", usage: "ordos trigger update <trigger> --draft <draft> --file <json-or-yaml-file|->", call: updateTrigger},
	{name: "trigger delete", summary: "Remove a trigger from a definitions draft.", usage: "ordos trigger delete <trigger> --draft <draft>", call: deleteTrigger},
	{name: "trigger list", summary: "List published trigger definitions.", usage: "ordos trigger list [--limit <n>] [--cursor <cursor>]", call: listTriggerDefinitions},
	{name: "trigger read", summary: "Read a published trigger definition.", usage: "ordos trigger read <trigger>", call: readTriggerDefinition},
	{name: "entries list", summary: "Read an element's sections and entries.", usage: "ordos entries list <type/id>", call: listEntries},
	{name: "entries put", summary: "Create an entry or change the fields given.", usage: "ordos entries put <type/id> <key> [--title <text>] [--section <key>] [--state open|done|failed|cancelled] [--who person|ordos] [--link <url>] [--detail <text>] [--clear <field>]...", call: putEntry},
	{name: "entries delete", summary: "Delete an entry; its history keeps the deletion.", usage: "ordos entries delete <type/id> <key>", call: deleteEntry},
	{name: "entries history", summary: "Read an entry's changes.", usage: "ordos entries history <type/id> <key>", call: entryHistory},
	{name: "entries approve", summary: "Approve an open entry awaiting a person.", usage: "ordos entries approve <type/id> <key> [--comment <text>]", call: decideEntryCommand("approve")},
	{name: "entries refuse", summary: "Refuse an open entry awaiting a person.", usage: "ordos entries refuse <type/id> <key> [--comment <text>]", call: decideEntryCommand("refuse")},
	{name: "memory list", summary: "List memory entries.", usage: "ordos memory list [<prefix>] [--element <type/id>] [--state <state>]... [--index-state <state>] [--updated-after <time>] [--updated-before <time>] [--language <code>]... [--order-by key|updated] [--page-size <n>] [--page-token <token>]", call: corpusCommand(corpus.Memory, "list")},
	{name: "memory read", summary: "Read a memory entry, or one of its revisions.", usage: "ordos memory read <key> [--element <type/id>] [--content] [--revision <n>] [--ignore-missing]", call: corpusCommand(corpus.Memory, "read")},
	{name: "memory search", summary: "Search global memory by meaning and by words.", usage: "ordos memory search <query> [--mode hybrid|vector|text] [--prefix <prefix>] [--updated-after <time>] [--updated-before <time>] [--language <code>]... [--limit <n>]", call: corpusCommand(corpus.Memory, "search")},
	{name: "memory write", summary: "Create a memory entry, or replace the version --etag names.", usage: "ordos memory write <key> [--element <type/id>] (--summary <text> (--file <file|-> | --text <text>) [--media-type <type>] [--language <code>] [--ref <url>]... | --document <file|->) [--base <revision>] [--etag <etag> | --force]", call: corpusCommand(corpus.Memory, "write")},
	{name: "memory delete", summary: "Delete a memory entry. Runs keep the revisions they cite.", usage: "ordos memory delete <key> [--element <type/id>] (--etag <etag> | --force)", call: corpusCommand(corpus.Memory, "delete")},
	{name: "memory exclude", summary: "Hide a memory entry from job contexts and searches.", usage: "ordos memory exclude <key> [--element <type/id>] (--etag <etag> | --force)", call: corpusCommand(corpus.Memory, "exclude")},
	{name: "memory include", summary: "Include a memory entry in job contexts and searches again.", usage: "ordos memory include <key> [--element <type/id>] (--etag <etag> | --force)", call: corpusCommand(corpus.Memory, "include")},
	{name: "memory revisions", summary: "List the changes of a memory entry.", usage: "ordos memory revisions <key> [--element <type/id>] [--page-size <n>] [--page-token <token>]", call: corpusCommand(corpus.Memory, "revisions")},
	{name: "memory reindex", summary: "Index a memory entry for search again.", usage: "ordos memory reindex <key> [--element <type/id>]", call: corpusCommand(corpus.Memory, "reindex")},
	{name: "knowledge list", summary: "List knowledge entries.", usage: "ordos knowledge list [<prefix>] [--state <state>]... [--index-state <state>] [--updated-after <time>] [--updated-before <time>] [--language <code>]... [--source <name>]... [--order-by key|updated] [--page-size <n>] [--page-token <token>]", call: corpusCommand(corpus.Knowledge, "list")},
	{name: "knowledge read", summary: "Read a knowledge entry, or one of its revisions.", usage: "ordos knowledge read <key> [--content] [--revision <n>] [--ignore-missing]", call: corpusCommand(corpus.Knowledge, "read")},
	{name: "knowledge search", summary: "Search global knowledge by meaning and by words.", usage: "ordos knowledge search <query> [--mode hybrid|vector|text] [--prefix <prefix>] [--updated-after <time>] [--updated-before <time>] [--language <code>]... [--source <name>]... [--limit <n>]", call: corpusCommand(corpus.Knowledge, "search")},
	{name: "knowledge write", summary: "Create a knowledge entry, or replace the version --etag names.", usage: "ordos knowledge write <key> (--summary <text> (--file <file|-> | --text <text>) [--media-type <type>] [--language <code>] [--ref <url>]... --source-name <name> --source-id <id> [--source-url <url>] [--source-version <version>] | --document <file|->) [--etag <etag> | --force]", call: corpusCommand(corpus.Knowledge, "write")},
	{name: "knowledge delete", summary: "Delete a knowledge entry. Runs keep the revisions they cite.", usage: "ordos knowledge delete <key> (--etag <etag> | --force)", call: corpusCommand(corpus.Knowledge, "delete")},
	{name: "knowledge exclude", summary: "Hide a knowledge entry from job contexts and searches.", usage: "ordos knowledge exclude <key> (--etag <etag> | --force)", call: corpusCommand(corpus.Knowledge, "exclude")},
	{name: "knowledge include", summary: "Include a knowledge entry in job contexts and searches again.", usage: "ordos knowledge include <key> (--etag <etag> | --force)", call: corpusCommand(corpus.Knowledge, "include")},
	{name: "knowledge revisions", summary: "List the changes of a knowledge entry.", usage: "ordos knowledge revisions <key> [--page-size <n>] [--page-token <token>]", call: corpusCommand(corpus.Knowledge, "revisions")},
	{name: "knowledge reindex", summary: "Index a knowledge entry for search again.", usage: "ordos knowledge reindex <key>", call: corpusCommand(corpus.Knowledge, "reindex")},
	{name: "knowledge files list", summary: "List the files of a knowledge entry.", usage: "ordos knowledge files list <entry> [<prefix>] [--recursive] [--text <text>] [--order-by key|updated|size] [--page-size <n>] [--page-token <token>]", call: filesCommand(files.Knowledge, "list")},
	{name: "knowledge files get", summary: "Download files of a knowledge entry.", usage: "ordos knowledge files get <entry> <key>... <destination|-> [--recursive | --extract] [--ignore-missing]", call: filesCommand(files.Knowledge, "get")},
	{name: "knowledge files put", summary: "Add a file to a knowledge entry, or replace the version --etag names.", usage: "ordos knowledge files put <entry> <source|-> <key> [--recursive | --archive] [--etag <etag> | --force]", call: filesCommand(files.Knowledge, "put")},
	{name: "knowledge files sync", summary: "Send the changed files of a directory to a knowledge entry.", usage: "ordos knowledge files sync <entry> <directory> [<prefix>] [--delete] [--force] [--dry-run]", call: filesCommand(files.Knowledge, "sync")},
	{name: "knowledge files delete", summary: "Delete a file of a knowledge entry.", usage: "ordos knowledge files delete <entry> <key> [--etag <etag>]", call: filesCommand(files.Knowledge, "delete")},
	{name: "files list", summary: "List global files, or those an element changed.", usage: "ordos files list [<prefix>] [--element <type/id>] [--recursive] [--text <text>] [--label <name=value>]... [--label-prefix <name=value>]... [--updated-after <time>] [--updated-before <time>] [--order-by key|updated|size] [--page-size <n>] [--page-token <token>]", call: filesCommand(files.Files, "list")},
	{name: "files get", summary: "Download files.", usage: "ordos files get <key>... <destination|-> [--element <type/id>] [--recursive | --extract] [--ignore-missing]", call: filesCommand(files.Files, "get")},
	{name: "files put", summary: "Create a file, or replace the version --etag names.", usage: "ordos files put <source|-> <key> [--element <type/id>] [--recursive | --archive] [--etag <etag> | --force]", call: filesCommand(files.Files, "put")},
	{name: "files sync", summary: "Send the changed files of a directory.", usage: "ordos files sync <directory> [<prefix>] [--element <type/id>] [--delete] [--force] [--dry-run]", call: filesCommand(files.Files, "sync")},
	{name: "files labels", summary: "Read or change a file's labels.", usage: "ordos files labels <key> [<name=value>...] [--element <type/id>] [--remove <name>]... [--replace] [--etag <etag>]", call: filesCommand(files.Files, "labels")},
	{name: "files rename", summary: "Move a global file to a free key.", usage: "ordos files rename <key> <new-key> [--etag <etag>]", call: filesCommand(files.Files, "rename")},
	{name: "files delete", summary: "Delete a file.", usage: "ordos files delete <key> [--element <type/id>] [--etag <etag>]", call: filesCommand(files.Files, "delete")},
	{name: "contexts list", summary: "List the elements whose runs changed memory or files.", usage: "ordos contexts list [--prefix <prefix>] [--element-type <type>] [--element-state open|closed] [--updated-after <time>] [--updated-before <time>] [--order-by key|updated] [--page-size <n>] [--page-token <token>]", call: corpusCall(cli.Caller.ListContexts)},
	{name: "contexts search", summary: "Search what the elements changed in memory.", usage: "ordos contexts search <query> [--element-type <type>] [--element-state open|closed] [--mode hybrid|vector|text] [--prefix <prefix>] [--updated-after <time>] [--updated-before <time>] [--language <code>]... [--limit <n>]", call: corpusCall(cli.Caller.SearchContexts)},
	{name: "index status", summary: "Read the state of the search index.", usage: "ordos index status [--request <request>]", call: corpusCall(cli.Caller.IndexStatus)},
	{name: "index rebuild", summary: "Index every memory and knowledge entry again.", usage: "ordos index rebuild", call: corpusCall(cli.Caller.RebuildIndex)},

	{name: "run start", summary: "Start a workflow run for an element, with an optional event.", usage: "ordos run start <workflow> --element <type> --id <id> [--event <name>] [--body <file>]", call: startRun},
	{name: "run list", summary: "List runs, optionally filtered by workflow, element or state.", usage: "ordos run list [--workflow <id>] [--element <type> --id <id>] [--state <state>] [--limit <n>] [--cursor <cursor>]", call: runPages{}.list},
	{name: "run show", summary: "Show a run and its current state.", usage: "ordos run show <run>", call: readRun},
	{name: "run events", summary: "Read a run's engine events.", usage: "ordos run events <run> [--limit <n>] [--cursor <cursor>]", call: readRunEvents},
	{name: "run jobs", summary: "List a run's job executions.", usage: "ordos run jobs <run> [--limit <n>] [--cursor <cursor>]", call: listRunJobs},
	{name: "run stop", summary: "Permanently cancel a queued, running or paused run.", usage: "ordos run stop <run>", call: stopRun},
	{name: "run resume", summary: "Resume a paused run.", usage: "ordos run resume <run>", call: resumeRun},
	{name: "run pause", summary: "Pause a run.", usage: "ordos run pause <run>", call: pauseRun},
	{name: "run forget-history", summary: "Delete a run's activity and release the versions only it cites.", usage: "ordos run forget-history <run>", call: forgetRunHistory},
	{name: "conversations list", summary: "List the conversations of agents, newest first. Those of trials are listed when a run, a job run or the element type trial is given.", usage: "ordos conversations list [--element <type> [--id <id>]] [--run <run>] [--job-run <job-run>] [--source acp|upload] [--text <text>] [--from <time>] [--to <time>] [--limit <n>] [--cursor <cursor>]", call: listConversations},
	{name: "conversations read", summary: "Print a conversation, or with --json one message per line as JSON.", usage: "ordos conversations read <conversation> [--follow] [--json]", call: readConversation},
	{name: "conversations upload", summary: "Attach a conversation to a run or an element. By default, .json, .jsonl and .ndjson files contain messages. Other text is split into agent messages as needed.", usage: "ordos conversations upload <file|-> --title <title> [--agent <name>] [--run <run> | --element <type> --id <id>] [--format messages|text]", call: uploadConversation},
	{name: "trial start", summary: "Run a workflow of a draft, one of its steps or one of its jobs. The run and log commands take the ID of a trial.", usage: "ordos trial start <workflow> --draft <draft> [--step <step>] [--job <job>] [--element <type> --id <id>] [--copy-context] [--event <name>] [--body <file>] [--replay <run> [--visit <step-entry>]] [--mock <job>:<number>=<file>]... [--arm <experiment>=<arm>]...", call: startTrial},
	{name: "trial list", summary: "List trials, optionally filtered by draft, workflow, element or state.", usage: "ordos trial list [--draft <draft>] [--workflow <id>] [--element <type> --id <id>] [--state <state>] [--limit <n>] [--cursor <cursor>]", call: runPages{trials: true}.list},
	{name: "step stop", summary: "Stop the current step and mark its run as failed.", usage: "ordos step stop <run> <step> [--grace <duration>]", call: stopStep},

	{name: "workflow pause", summary: "Pause workflow scheduling while current jobs finish.", usage: "ordos workflow pause <workflow>", call: pauseWorkflow},
	{name: "workflow resume", summary: "Resume a paused workflow.", usage: "ordos workflow resume <workflow>", call: resumeWorkflow},
	{name: "workflow stop", summary: "Permanently cancel all unfinished runs of a workflow.", usage: "ordos workflow stop <workflow>", call: stopWorkflow},

	{name: "project selftest", summary: "Run an installation check and wait for its result.", usage: "ordos project selftest [--timeout <duration>] [--no-wait]", call: startSelftest},
	{name: "project selftest status", summary: "Show the latest installation check without starting another.", usage: "ordos project selftest status", call: readSelftest},

	{name: "standby", summary: "Stop accepting new work and put ordos on standby.", usage: "ordos standby [--force]", call: standby},
	{name: "resume", summary: "Resume an ordos project on standby.", usage: "ordos resume", call: resumeProject},

	{name: "log", summary: "Read a job execution's log, optionally following new output.", usage: "ordos log <run> <execution-id> [--follow]", call: readLog},
	{name: "trigger-calls list", summary: "List received trigger calls.", usage: "ordos trigger-calls list [--search <text>] [--result started|none|fault] [--limit <n>] [--cursor <cursor>]", call: listTriggerCalls},
	{name: "trigger-calls read", summary: "Read a received trigger call.", usage: "ordos trigger-calls read <id>", call: readTriggerCall},
	{name: "settings read", summary: "Read the project's runtime settings.", usage: "ordos settings read", call: readSettings},
	{name: "settings update", summary: "Update runtime settings from a JSON patch file.", usage: "ordos settings update --file <json-file|->", call: updateSettings},
	{name: "health", summary: "Check server availability without requiring authentication.", usage: "ordos health", call: readHealth},
}

// offers reports whether the client can run a command.
func (c *client) offers(command command) bool { return c.jobToken == nil || !command.connects }

// find returns the longest matching command prefix and remaining arguments.
func (c *client) find(args []string) (*command, []string) {
	for _, want := range []int{3, 2, 1} {
		if len(args) < want {
			continue
		}
		named := strings.Join(args[:want], " ")
		for at := range commands {
			if commands[at].name == named && c.offers(commands[at]) {
				return &commands[at], args[want:]
			}
		}
	}
	return nil, nil
}

// parser reads interspersed flags and positional arguments for one command.
type parser struct {
	command *command
	client  *client
	flags   *flag.FlagSet
	usage   string
	args    []string
}

// flagProvided distinguishes omission from explicit zero values. For example,
// --limit 0 must reach server validation instead of selecting its default page.
func (p *parser) flagProvided(name string) bool {
	provided := false
	p.flags.Visit(func(flag *flag.Flag) {
		if flag.Name == name {
			provided = true
		}
	})
	return provided
}

// read accepts flags anywhere, including after positional arguments, and
// requires exactly want positional arguments rather than ignoring extras.
func (p *parser) read(want int) ([]string, error) {
	positional, err := parseFlags(p.flags, p.args)
	if err != nil {
		return nil, &mistyped{err: err}
	}
	if len(positional) != want {
		return nil, &mistyped{err: fmt.Errorf(
			"%s: got %d positional arguments, want %d", p.usage, len(positional), want)}
	}
	return positional, nil
}

// mistyped marks syntax errors that should include usage, unlike API failures.
type mistyped struct{ err error }

func (m *mistyped) Error() string { return m.err.Error() }
func (m *mistyped) Unwrap() error { return m.err }

// words accepts repeated flags such as --state running --state queued.
// Values are not comma-split because a comma can belong to one value.
type words []string

// String joins values for flag display.
func (w *words) String() string {
	if w == nil {
		return ""
	}
	return strings.Join(*w, " ")
}

// Set appends one flag value.
func (w *words) Set(value string) error {
	*w = append(*w, value)
	return nil
}
