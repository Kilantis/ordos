package ordoscli

import (
	"context"
	"errors"
	"flag"
	"io"
	"net/http"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/api"
)

func TestFind_LongestPrefix(t *testing.T) {
	// Match two-word commands before single words; preserve their remaining arguments.
	cases := []struct {
		name string
		args []string
		want string
		left []string
	}{
		{name: "two words", args: []string{"run", "show", "r-1"}, want: "run show", left: []string{"r-1"}},
		{name: "one word", args: []string{"health"}, want: "health", left: []string{}},
		{name: "single command with arguments", args: []string{"log", "e-1"}, want: "log", left: []string{"e-1"}},
		{name: "a group is not a command", args: []string{"run"}, want: "", left: nil},
		{name: "unknown command", args: []string{"frobnicate"}, want: "", left: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			command, left := (&client{}).find(c.args)
			if c.want == "" {
				if command != nil {
					t.Fatalf("want no command, got %q", command.name)
				}
				return
			}
			if command == nil {
				t.Fatalf("want the command %q, got none", c.want)
			}
			if command.name != c.want {
				t.Errorf("want %q, got %q", c.want, command.name)
			}
			if strings.Join(left, " ") != strings.Join(c.left, " ") {
				t.Errorf("remaining arguments = %v, want %v", left, c.left)
			}
		})
	}
}

func TestRead_InterspersedFlags(t *testing.T) {
	// Flags after a positional argument must still be parsed.
	p := &parser{
		flags: flag.NewFlagSet("run start", flag.ContinueOnError),
		usage: "ordos run start <workflow>",
		args:  []string{"build", "--element", "branch", "--id", "main"},
	}
	element := p.flags.String("element", "", "")
	id := p.flags.String("id", "", "")
	named, err := p.read(1)
	if err != nil {
		t.Fatalf("parse command: %v", err)
	}
	if len(named) != 1 || named[0] != "build" {
		t.Errorf("want [build], got %v", named)
	}
	if *element != "branch" || *id != "main" {
		t.Errorf("want the element branch/main, got %s/%s", *element, *id)
	}
}

func TestRead_ArgumentCount(t *testing.T) {
	// Missing and extra arguments must identify the required syntax.
	for _, args := range [][]string{{}, {"r-1", "r-2"}} {
		p := &parser{
			flags: flag.NewFlagSet("run show", flag.ContinueOnError),
			usage: "ordos run show <run>",
			args:  args,
		}
		p.flags.SetOutput(io.Discard)
		_, err := p.read(1)
		if err == nil {
			t.Fatalf("want a refusal for %v, got none", args)
		}
		if !strings.Contains(err.Error(), "ordos run show <run>") {
			t.Errorf("error %q does not include command usage", err.Error())
		}
	}
}

func TestRun_UnknownCommand(t *testing.T) {
	// Unknown commands fail locally and identify the unrecognized input.
	transport := &recorder{}
	c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
	err := run(context.Background(), c, []string{"frobnicate"}, io.Discard, io.Discard)
	if err == nil {
		t.Fatal("want a refusal, got none")
	}
	if !strings.Contains(err.Error(), `unknown command "frobnicate"`) {
		t.Errorf("error does not identify unknown command: %q", err.Error())
	}
	if len(transport.requests) != 0 {
		t.Errorf("want no requests, got %d", len(transport.requests))
	}
}

func TestRun_NoArguments(t *testing.T) {
	// No arguments prints available commands without making requests.
	transport := &recorder{}
	c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
	out := &strings.Builder{}
	if err := run(context.Background(), c, nil, out, io.Discard); err != nil {
		t.Fatalf("print help: %v", err)
	}
	for _, name := range []string{"profile", "workflow", "service-account", "health"} {
		if !strings.Contains(out.String(), "  "+name+" ") {
			t.Errorf("help omits top-level command %q", name)
		}
	}
	if strings.Contains(out.String(), "ordos workflow create") || strings.Contains(out.String(), "--draft") {
		t.Errorf("top-level help includes nested commands: %s", out.String())
	}
	if len(transport.requests) != 0 {
		t.Errorf("want no requests, got %d", len(transport.requests))
	}
}

func TestRun_ServerFlagPosition(t *testing.T) {
	// --server works globally and after the command.
	for _, args := range [][]string{
		{"--server", "https://elsewhere.example", "health"},
		{"health", "--server", "https://elsewhere.example"},
	} {
		transport := &recorder{}
		c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
		if err := run(context.Background(), c, args, io.Discard, io.Discard); err != nil {
			t.Fatalf("read health with server override: %v", err)
		}
		if got, want := transport.requests[0].URL.String(), "https://elsewhere.example/api/v1/health"; got != want {
			t.Errorf("want %s, got %s", want, got)
		}
	}
}

func TestRun_SyntaxErrorOutput(t *testing.T) {
	// `ordos run list --nope > runs.txt` must not put usage in redirected stdout.
	for _, args := range [][]string{{"--nope"}, {"run", "list", "--nope"}} {
		transport := &recorder{}
		c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
		out, bad := &strings.Builder{}, &strings.Builder{}
		err := run(context.Background(), c, args, out, bad)
		if err == nil {
			t.Fatalf("want a refusal of %v, got none", args)
		}
		if out.String() != "" {
			t.Errorf("want nothing on the standard output, got %q", out.String())
		}
		if !strings.Contains(err.Error(), "-nope") {
			t.Errorf("error does not identify invalid flag: %q", err.Error())
		}
		if !strings.Contains(bad.String(), "usage: ordos") {
			t.Errorf("stderr does not include usage: %q", bad.String())
		}
		if len(transport.requests) != 0 {
			t.Errorf("want no requests, got %d", len(transport.requests))
		}
	}
}

func TestRun_HelpOutput(t *testing.T) {
	// Explicit help is successful output and belongs on stdout.
	for _, args := range [][]string{{"-h"}, {"run", "list", "-h"}} {
		transport := &recorder{}
		c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
		out, bad := &strings.Builder{}, &strings.Builder{}
		if err := run(context.Background(), c, args, out, bad); err != nil {
			t.Fatalf("print command help: %v", err)
		}
		if !strings.Contains(out.String(), "usage: ordos") {
			t.Errorf("stdout %q omits usage", out.String())
		}
		if bad.String() != "" {
			t.Errorf("want nothing on the error output, got %q", bad.String())
		}
		if len(transport.requests) != 0 {
			t.Errorf("want no requests, got %d", len(transport.requests))
		}
	}
}

func TestRun_APIErrorOmitsUsage(t *testing.T) {
	// A server refusal does not imply incorrect command syntax.
	for _, args := range [][]string{{"health"}, {"run", "list"}} {
		transport := &recorder{answers: []answer{{status: http.StatusForbidden, body: `{"errorCode":"FORBIDDEN","message":"no"}`}}}
		c := &client{server: "https://project.example", web: &http.Client{Transport: transport}}
		out, bad := &strings.Builder{}, &strings.Builder{}
		err := run(context.Background(), c, args, out, bad)
		var refusal *api.Failure
		if !errors.As(err, &refusal) {
			t.Fatalf("want API refusal for %v, got %v", args, err)
		}
		if bad.String() != "" {
			t.Errorf("unexpected usage for API failure from %v: %q", args, bad.String())
		}
	}
}

func TestRun_GroupHelp(t *testing.T) {
	for _, test := range []struct {
		args   []string
		want   string
		absent string
	}{
		{[]string{"profile"}, "Save a server connection", "--fetch-ca"},
		{[]string{"profile", "--help"}, "Save a server connection", "--fetch-ca"},
		{[]string{"workflow", "--help"}, "Pause workflow scheduling", "Add a trigger"},
		{[]string{"trigger", "-h"}, "Add a trigger to a definitions draft", "Upload a tar archive"},
		{[]string{"service-account", "key", "--help"}, "Register an existing public key", "--file"},
	} {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			var out, bad strings.Builder
			if err := run(t.Context(), &client{}, test.args, &out, &bad); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), test.want) || strings.Contains(out.String(), test.absent) {
				t.Fatalf("help does not match its command level: %s", out.String())
			}
			if bad.Len() != 0 {
				t.Fatalf("help wrote to stderr: %s", bad.String())
			}
		})
	}
}

func TestRun_EachCommandHasDescribedHelp(t *testing.T) {
	for _, command := range commands {
		t.Run(command.name, func(t *testing.T) {
			var out, bad strings.Builder
			args := append(strings.Fields(command.name), "--help")
			if err := run(t.Context(), &client{}, args, &out, &bad); err != nil {
				t.Fatal(err)
			}
			if command.summary == "" || !strings.HasPrefix(out.String(), command.summary+"\n\n") {
				t.Fatalf("help omits its explanation: %s", out.String())
			}
			usage := strings.Index(out.String(), "usage: "+command.usage)
			flags := strings.Index(out.String(), "\nFlags:\n")
			if usage < 0 || flags < usage || !strings.Contains(out.String()[flags:], "--help") {
				t.Fatalf("help omits usage or flags below it: %s", out.String())
			}
			if bad.Len() != 0 {
				t.Fatalf("help wrote to stderr: %s", bad.String())
			}
		})
	}
}

func TestRun_EveryCommandGroupHasHelp(t *testing.T) {
	groups := map[string]bool{}
	for _, command := range commands {
		parts := strings.Fields(command.name)
		for count := 1; count < len(parts); count++ {
			groups[strings.Join(parts[:count], " ")] = true
		}
	}
	for group := range groups {
		t.Run(group, func(t *testing.T) {
			var out strings.Builder
			args := append(strings.Fields(group), "--help")
			if err := run(t.Context(), &client{}, args, &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "Commands:") || strings.HasPrefix(out.String(), "\n") {
				t.Fatalf("missing group description or children: %s", out.String())
			}
		})
	}
}

func TestRun_CommandHelpExplainsFlagsAndChildren(t *testing.T) {
	var out strings.Builder
	if err := run(t.Context(), &client{}, []string{"project", "selftest", "--help"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"status", "Show the latest installation check", "--timeout", "how long to wait", "default: 15m0s", "--no-wait", "without waiting"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help omits %q: %s", want, out.String())
		}
	}
}
