package ordoscli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"

	"code.kilantis.com/ordos/internal/definitions/folder"
)

func createWorkflow(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return editDraftDefinition(ctx, c, out, p, "workflows", "create")
}
func updateWorkflow(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return editDraftDefinition(ctx, c, out, p, "workflows", "update")
}
func deleteWorkflow(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return editDraftDefinition(ctx, c, out, p, "workflows", "delete")
}
func listWorkflowDefinitions(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return listDefinitions(ctx, c, out, p, []string{"definitions", "workflows"})
}
func readWorkflowDefinition(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return readDefinition(ctx, c, out, p, []string{"definitions", "workflows"})
}
func createTrigger(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return editDraftDefinition(ctx, c, out, p, "triggers", "create")
}
func updateTrigger(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return editDraftDefinition(ctx, c, out, p, "triggers", "update")
}
func deleteTrigger(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return editDraftDefinition(ctx, c, out, p, "triggers", "delete")
}
func listTriggerDefinitions(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return listDefinitions(ctx, c, out, p, []string{"definitions", "triggers"})
}
func readTriggerDefinition(ctx context.Context, c *client, out io.Writer, p *parser) error {
	return readDefinition(ctx, c, out, p, []string{"definitions", "triggers"})
}

// Individual CLI definition files are limited to 1 MiB; complete drafts allow more.
const maxDefinitionBytes = folder.MaxFileBytes

func readDefinitionFile(name string, stdin io.Reader) (json.RawMessage, error) {
	return readDefinitionInput(name, stdin, maxDefinitionBytes)
}

func readDefinitionInput(name string, stdin io.Reader, limit int) (json.RawMessage, error) {
	input := stdin
	if name != "-" {
		file, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		input = file
	}
	data, err := io.ReadAll(io.LimitReader(input, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read definition: %w", err)
	}
	return folder.ToJSON(data, limit)
}

func readDefinition(ctx context.Context, c *client, out io.Writer, p *parser, collection []string) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, append(append([]string{}, collection...), named[0]), nil, nil)
}

func listDefinitions(ctx context.Context, c *client, out io.Writer, p *parser, collection []string) error {
	limit := p.flags.Int("limit", 50, "maximum definitions per page")
	cursor := p.flags.String("cursor", "", "continuation cursor from the previous page")
	if _, err := p.read(0); err != nil {
		return err
	}
	query := url.Values{"limit": {strconv.Itoa(*limit)}}
	if *cursor != "" {
		query.Set("cursor", *cursor)
	}
	return callDefinition(ctx, c, out, http.MethodGet, collection, query, nil)
}

func callDefinition(ctx context.Context, c *client, out io.Writer, method string, path []string, query url.Values, body any) error {
	var response json.RawMessage
	if err := c.call(ctx, method, path, query, body, &response); err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(response)
}
