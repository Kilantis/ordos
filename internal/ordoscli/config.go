package ordoscli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/configfiles"
)

// readConfigFiles reads the configuration files of paths, by file name: a
// directory gives its .yaml, .yml and .json files, excluding dot-files.
// The second map records each file's directory for relative references.
func readConfigFiles(paths []string) (map[string][]byte, map[string]string, error) {
	var names []string
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, nil, err
		}
		if !info.IsDir() {
			names = append(names, path)
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range entries {
			ext := strings.ToLower(filepath.Ext(entry.Name()))
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || (ext != ".yaml" && ext != ".yml" && ext != ".json") {
				continue
			}
			names = append(names, filepath.Join(path, entry.Name()))
		}
	}
	files := map[string][]byte{}
	directories := map[string]string{}
	for _, name := range names {
		content, err := readLimited(name, configfiles.MaxFileBytes)
		if err != nil {
			return nil, nil, err
		}
		base := filepath.Base(name)
		if _, twice := files[base]; twice {
			return nil, nil, fmt.Errorf("%s: another selected file has the same name", name)
		}
		files[base] = content
		directories[base] = filepath.Dir(name)
	}
	return files, directories, nil
}

func readLimited(path string, limit int64) ([]byte, error) {
	opened, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	content, err := io.ReadAll(io.LimitReader(opened, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("%s: at most %d bytes", path, limit)
	}
	return content, nil
}

// syncConfig sends configuration and referenced values to ordos.
// --env-file takes precedence over the environment; file references are
// relative to the configuration file that declares them.
func syncConfig(ctx context.Context, c *client, out io.Writer, p *parser) error {
	replace := p.flags.Bool("replace", false, "make each selected subject exactly what its file declares: remove undeclared entries and reset undeclared settings")
	expectedRevision := p.flags.String("expected-revision", "", "apply only if the configuration still matches this preview `revision`")
	dryRun := p.flags.Bool("dry-run", false, "show the changes, changing nothing")
	envFile := p.flags.String("env-file", "", "read NAME=value lines from this `file`, before the environment")
	var ignore words
	p.flags.Var(&ignore, "ignore", "leave a `subject` or subject/name unchanged; repeat or separate with commas")
	paths, err := parseFlags(p.flags, p.args)
	if err != nil {
		return &mistyped{err: err}
	}
	if len(paths) == 0 {
		return &mistyped{err: fmt.Errorf("%s: give a configuration directory or files", p.usage)}
	}
	if _, err := configfiles.ParseIgnore(ignore); err != nil {
		return &mistyped{err: err}
	}
	files, directories, err := readConfigFiles(paths)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return writeLine(out, "no configuration to synchronize")
	}
	declared := map[string]string{}
	if *envFile != "" {
		content, err := readLimited(*envFile, configfiles.MaxFileBytes)
		if err != nil {
			return err
		}
		if declared, err = configfiles.ParseEnv(string(content)); err != nil {
			return fmt.Errorf("%s: %w", *envFile, err)
		}
	}
	environment := map[string]string{}
	attachments := map[string]string{}
	attachmentPaths := map[string]string{}
	for _, filename := range slices.Sorted(maps.Keys(files)) {
		names, references, err := configfiles.References(map[string][]byte{filename: files[filename]})
		if err != nil {
			return err
		}
		for _, name := range names {
			if value, found := declared[name]; found {
				environment[name] = value
			} else if value, found := os.LookupEnv(name); found {
				environment[name] = value
			}
		}
		for _, reference := range references {
			path := reference
			if !filepath.IsAbs(path) {
				path = filepath.Join(directories[filename], reference)
			}
			path, err = filepath.Abs(path)
			if err != nil {
				return err
			}
			// Attachments are keyed by the reference in the API request.
			// Refuse a collision rather than sending one file for two paths.
			if previous, found := attachmentPaths[reference]; found && previous != path {
				return fmt.Errorf("file reference %q resolves to both %s and %s; use distinct references", reference, previous, path)
			}
			attachmentPaths[reference] = path
			content, err := readLimited(path, 64<<10)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			attachments[reference] = string(content)
		}
	}
	request := api.ConfigurationSync{Files: map[string]string{}, Environment: environment, Attachments: attachments, Replace: *replace, Ignore: ignore, DryRun: *dryRun, ExpectedRevision: *expectedRevision}
	for name, content := range files {
		request.Files[name] = string(content)
	}
	var result api.ConfigurationSyncResult
	if err := c.call(ctx, http.MethodPost, []string{"configuration:sync"}, nil, request, &result); err != nil {
		return err
	}
	if err := writeConfigChanges(out, result.Changes); err != nil {
		return err
	}
	if *dryRun && result.Revision != "" {
		if err := writeLine(out, "revision: "+result.Revision); err != nil {
			return err
		}
	}
	if len(result.Missing) > 0 {
		problems := make([]string, len(result.Missing))
		for at, missing := range result.Missing {
			problems[at] = missing.Subject + "/" + missing.Name + ": " + missing.Problem
		}
		return fmt.Errorf("nothing changed; these entries need a value:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

func writeConfigChanges(out io.Writer, changes []api.ConfigurationChange) error {
	if len(changes) == 0 {
		return writeLine(out, "no configuration to synchronize")
	}
	rows := make([][]string, len(changes))
	for at, change := range changes {
		written := change.Change
		if change.Before != "" || change.After != "" {
			written = change.Before + " → " + change.After
		}
		rows[at] = []string{change.Subject, change.Name, written}
	}
	return writeTable(out, []string{"SUBJECT", "NAME", "CHANGE"}, rows)
}

// exportConfig writes the project's configuration as the files sync reads.
func exportConfig(ctx context.Context, c *client, out io.Writer, p *parser) error {
	output := p.flags.String("output", "", "empty or new `directory` to write")
	if _, err := p.read(0); err != nil {
		return err
	}
	if *output == "" {
		return &mistyped{err: errors.New("--output is required")}
	}
	var exported struct {
		Files map[string]string `json:"files"`
	}
	if err := c.call(ctx, http.MethodGet, []string{"configuration", "files"}, url.Values{}, nil, &exported); err != nil {
		return err
	}
	if err := emptyDirectory(*output); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(exported.Files)) {
		if filepath.Base(name) != name || strings.HasPrefix(name, ".") {
			return fmt.Errorf("the server named an unsafe file %q", name)
		}
		if err := os.WriteFile(filepath.Join(*output, name), []byte(exported.Files[name]), 0o644); err != nil {
			return err
		}
	}
	return writeLine(out, fmt.Sprintf("configuration written to %s; secret and registry passwords are read from the environment or --env-file when synchronized", *output))
}
