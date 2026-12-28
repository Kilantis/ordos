package ordoscli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
)

// metadataFlag collects repeated --meta key=value flags for a publication.
type metadataFlag map[string]string

func (m metadataFlag) String() string { return showMetadata(m) }

func (m metadataFlag) Set(assignment string) error {
	key, value, found := strings.Cut(assignment, "=")
	if !found {
		return fmt.Errorf("want key=value, got %q", assignment)
	}
	if _, repeated := m[key]; repeated {
		return fmt.Errorf("metadata key %q is given twice", key)
	}
	m[key] = value
	return nil
}

// validate checks metadata before a deployment creates or changes a draft.
func (m metadataFlag) validate() error {
	if err := definitions.CheckVersionMetadata(m); err != nil {
		return &mistyped{err: fmt.Errorf("--meta: %w", err)}
	}
	return nil
}

// versionNameFlag declares the --version-name flag of a publication.
func versionNameFlag(p *parser) *string {
	return p.flags.String("version-name", "", "short `name` of the published version, at most 24 characters")
}

// checkVersionName applies the server's check before anything changes.
func checkVersionName(name string) error {
	if err := definitions.CheckVersionName(name); err != nil {
		return &mistyped{err: fmt.Errorf("--version-name: %w", err)}
	}
	return nil
}

// showMetadata lists metadata as key=value pairs in key order.
func showMetadata(metadata map[string]string) string {
	pairs := make([]string, 0, len(metadata))
	for _, key := range slices.Sorted(maps.Keys(metadata)) {
		pairs = append(pairs, key+"="+metadata[key])
	}
	return strings.Join(pairs, ", ")
}

func versionPath(number int64) []string {
	return []string{"definitions", "versions", strconv.FormatInt(number, 10)}
}

// listDefinitionsVersions shows one page of versions, most recent first.
func listDefinitionsVersions(ctx context.Context, c *client, out io.Writer, p *parser) error {
	limit := p.flags.Int("limit", 0, "maximum versions per page")
	cursor := p.flags.String("cursor", "", "continuation cursor from the previous page")
	if _, err := p.read(0); err != nil {
		return err
	}
	query := url.Values{}
	setQueryValue(query, "cursor", *cursor)
	if p.flagProvided("limit") {
		query.Set("limit", strconv.Itoa(*limit))
	}
	var page api.DefinitionsVersionPage
	if err := c.call(ctx, http.MethodGet, []string{"definitions", "versions"}, query, nil, &page); err != nil {
		return err
	}
	rows := make([][]string, 0, len(page.Items))
	for _, version := range page.Items {
		row := []string{strconv.FormatInt(version.Version, 10), version.Name, showTime(version.PublishedAt), version.Author, showMetadata(version.Metadata)}
		for index, value := range row {
			if value == "" {
				row[index] = "-"
			}
		}
		rows = append(rows, row)
	}
	// writeList keeps metadata whole, where writeTable would shorten it.
	if err := writeList(out, []string{"VERSION", "NAME", "PUBLISHED", "AUTHOR", "METADATA"}, rows); err != nil {
		return err
	}
	return writeNext(out, "", page.Next)
}

// restoreDefinitionsVersion copies the definitions and assets of a version
// into a draft without publishing them: the named draft, or a new draft that
// starts from the current version, so publishing it brings the version back.
func restoreDefinitionsVersion(ctx context.Context, c *client, out io.Writer, p *parser) error {
	into := p.flags.String("draft", "", "`draft` to restore the version into instead of a new draft")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	number, err := strconv.ParseInt(named[0], 10, 64)
	if err != nil || number < 1 {
		return &mistyped{err: fmt.Errorf("version must be a number from 1, got %q", named[0])}
	}
	var draft api.DefinitionsDraft
	if *into != "" {
		if err := c.call(ctx, http.MethodGet, draftPath(*into), nil, nil, &draft); err != nil {
			return err
		}
	} else {
		creation := api.DraftCreation{Name: fmt.Sprintf("Version %d restored", number)}
		if err := c.call(ctx, http.MethodPost, []string{"definitions", "drafts"}, nil, creation, &draft); err != nil {
			return err
		}
	}
	restore := draftPath(draft.ID)
	restore[len(restore)-1] += ":restore"
	body := struct {
		Version int64  `json:"version"`
		ETag    string `json:"etag"`
	}{number, draft.ETag}
	var saved api.DefinitionsDraft
	if err := c.call(ctx, http.MethodPost, restore, nil, body, &saved); err != nil {
		return err
	}
	return writeLine(out, fmt.Sprintf("draft %s revision %d holds version %d with its assets, not published", saved.ID, saved.Revision, number))
}
