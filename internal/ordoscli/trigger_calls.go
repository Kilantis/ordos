package ordoscli

import (
	"context"
	"io"
	"net/http"
)

func readTriggerCall(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"triggers", "calls", named[0]}, nil, nil)
}
