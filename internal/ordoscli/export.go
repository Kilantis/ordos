package ordoscli

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/definitions/folder"
	"code.kilantis.com/ordos/internal/documents"
	"code.kilantis.com/ordos/internal/workflow"
)

// exportProject writes the current definitions and the configuration as a
// project folder, which ordos apply reads back.
func exportProject(ctx context.Context, c *client, out io.Writer, p *parser) error {
	output := p.flags.String("output", "", "empty or new `DIRECTORY` receiving the project folder")
	if _, err := p.read(0); err != nil {
		return err
	}
	if *output == "" {
		return &mistyped{err: errors.New("--output is required")}
	}
	if err := emptyDirectory(*output); err != nil {
		return err
	}
	version, err := latestVersion(ctx, c)
	if err != nil {
		return err
	}
	if version > 0 {
		if err := exportFolder(ctx, c, out, versionPath(version), "version "+strconv.FormatInt(version, 10), *output); err != nil {
			return err
		}
	}
	var exported struct {
		Files map[string]string `json:"files"`
	}
	if err := c.call(ctx, http.MethodGet, []string{"configuration", "files"}, nil, nil, &exported); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(exported.Files)) {
		if filepath.Base(name) != name || strings.HasPrefix(name, ".") {
			return fmt.Errorf("the server named an unsafe file %q", name)
		}
		target, err := os.OpenFile(filepath.Join(*output, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		_, err = target.WriteString(exported.Files[name])
		if err := errors.Join(err, target.Close()); err != nil {
			return err
		}
	}
	return writeLine(out, fmt.Sprintf("configuration written to %s; apply reads the secrets and the registry passwords from the environment or --env-file", *output))
}

// exportDefinitions writes a published version, the current one by default,
// or a draft as a project folder into an empty or new directory.
func exportDefinitions(ctx context.Context, c *client, out io.Writer, p *parser) error {
	version := p.flags.Int64("version", 0, "published `version` to export; the current one by default")
	draft := p.flags.String("draft", "", "`draft` to export instead of a published version")
	output := p.flags.String("output", "", "empty or new `DIRECTORY` receiving the definitions")
	if _, err := p.read(0); err != nil {
		return err
	}
	switch {
	case *output == "":
		return &mistyped{err: errors.New("--output is required")}
	case *version != 0 && *draft != "":
		return &mistyped{err: errors.New("export either --version or --draft")}
	case *version < 0:
		return &mistyped{err: fmt.Errorf("version must be a number from 1, got %d", *version)}
	}
	if err := emptyDirectory(*output); err != nil {
		return err
	}
	if *draft != "" {
		return exportFolder(ctx, c, out, draftPath(*draft), "draft "+*draft, *output)
	}
	if *version == 0 {
		var err error
		if *version, err = latestVersion(ctx, c); err != nil {
			return err
		}
		if *version == 0 {
			return errors.New("no version is published yet; export a draft with --draft")
		}
	}
	return exportFolder(ctx, c, out, versionPath(*version), "version "+strconv.FormatInt(*version, 10), *output)
}

// exportFolder writes the export of the version or the draft at path into an
// empty directory.
func exportFolder(ctx context.Context, c *client, out io.Writer, path []string, exported, directory string) error {
	path[len(path)-1] += ":export"
	response, err := c.stream(ctx, http.MethodGet, path, nil, nil, nil, 0)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	archive, err := os.CreateTemp("", "ordos-export-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	size, err := io.Copy(archive, response.Body)
	if err != nil {
		return fmt.Errorf("download the export: %w", err)
	}
	counts, err := extractFolder(archive, size, directory)
	if err != nil {
		return err
	}
	return writeLine(out, fmt.Sprintf("%s written to %s: %d workflows, %d triggers, %d project prompts, %d assets", exported, directory, counts[folder.WorkflowsDirectory], counts[folder.TriggersDirectory], counts[folder.PromptsDirectory], counts[documents.AssetsDirectory]))
}

// emptyDirectory creates directory or checks that it holds nothing.
func emptyDirectory(directory string) error {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("output directory %s is not empty", directory)
	}
	return nil
}

// extractFolder writes the regular files of a ZIP archive below directory and
// counts them by top-level directory, a workflow by its workflow.yaml.
func extractFolder(archive io.ReaderAt, size int64, directory string) (map[string]int, error) {
	reader, err := zip.NewReader(archive, size)
	if err != nil {
		return nil, fmt.Errorf("read the export: %w", err)
	}
	counts := map[string]int{}
	for _, file := range reader.File {
		if !file.Mode().IsRegular() || !filepath.IsLocal(file.Name) || strings.Contains(file.Name, `\`) {
			return nil, fmt.Errorf("the export holds an unexpected entry %q", file.Name)
		}
		target := filepath.Join(directory, filepath.FromSlash(file.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		if err := extractFile(file, target); err != nil {
			return nil, err
		}
		top, rest, _ := strings.Cut(file.Name, "/")
		id, main := strings.CutSuffix(rest, "/workflow.yaml")
		if top != folder.WorkflowsDirectory || main && workflow.IsID(id) {
			counts[top]++
		}
	}
	return counts, nil
}

func extractFile(file *zip.File, target string) error {
	source, err := file.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	destination, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644|file.Mode().Perm()&0o111)
	if err != nil {
		return err
	}
	if _, err := io.Copy(destination, source); err != nil {
		destination.Close()
		return err
	}
	return destination.Close()
}
