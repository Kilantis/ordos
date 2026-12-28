package ordoscli

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

func listAudit(ctx context.Context, c *client, out io.Writer, p *parser) error {
	filters := map[string]*string{}
	for _, filter := range []struct{ flag, parameter, usage string }{
		{"class", "class", "reads, writes or refusals"},
		{"principal", "principal", "caller, written as in a role assignment"},
		{"operation", "operation", "operation identifier of the OpenAPI document"},
		{"run", "run", "run whose jobs made the requests"},
		{"job-run", "jobRun", "job that made the requests"},
		{"text", "text", "part of a path or of a changed object's path"},
		{"from", "from", "RFC3339 time to start from, included"},
		{"to", "to", "RFC3339 time to stop at, excluded"},
		{"page-token", "pageToken", "nextPageToken of the previous page"},
	} {
		filters[filter.parameter] = p.flags.String(filter.flag, "", filter.usage)
	}
	size := p.flags.Int("page-size", 50, "maximum results per page")
	if _, err := p.read(0); err != nil {
		return err
	}
	query := url.Values{"pageSize": {strconv.Itoa(*size)}}
	for parameter, value := range filters {
		if *value != "" {
			query.Set(parameter, *value)
		}
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"audit"}, query, nil)
}
