package ordoscli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
)

func readSettings(ctx context.Context, c *client, out io.Writer, p *parser) error {
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"settings"}, nil, nil)
}

func updateSettings(ctx context.Context, c *client, out io.Writer, p *parser) error {
	file := p.flags.String("file", "", "JSON patch file, or - for stdin")
	if _, err := p.read(0); err != nil {
		return err
	}
	if *file == "" {
		return &mistyped{err: fmt.Errorf("--file is required")}
	}
	source := io.Reader(os.Stdin)
	if *file != "-" {
		opened, err := os.Open(*file)
		if err != nil {
			return err
		}
		defer opened.Close()
		source = opened
	}
	const maxSettingsBytes = 16 << 10
	data, err := io.ReadAll(io.LimitReader(source, maxSettingsBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxSettingsBytes {
		return fmt.Errorf("settings patch exceeds %d bytes", maxSettingsBytes)
	}
	data = bytes.TrimSpace(data)
	if !json.Valid(data) || len(data) == 0 || data[0] != '{' {
		return fmt.Errorf("settings patch must be a JSON object")
	}
	return callDefinition(ctx, c, out, http.MethodPatch, []string{"settings"}, nil, json.RawMessage(data))
}
