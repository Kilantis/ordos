package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/objects"
)

// Input attachments use an event ordinal and an encoded key. The manifest
// contains each event's complete file list; listing filters it locally.
// These types decode only the fields needed by list. The manifest command
// passes the original response through unchanged.
type inputManifestBody struct {
	Latest string               `json:"latest"`
	Events []inputManifestEvent `json:"events"`
}
type inputManifestEvent struct {
	ID    string           `json:"id"`
	Files []objects.Object `json:"files"`
}

func fetchInputManifest(ctx context.Context, h *host) (inputManifestBody, error) {
	request, err := h.newRequest(ctx, http.MethodGet, "input", nil, nil)
	if err != nil {
		return inputManifestBody{}, err
	}
	return decodeResource[inputManifestBody](h.send(request))
}
func findInputEvent(manifest inputManifestBody, id string) (inputManifestEvent, error) {
	for _, event := range manifest.Events {
		if event.ID == id {
			return event, nil
		}
	}
	return inputManifestEvent{}, fmt.Errorf("input %q not found", id)
}

// splitInputAddress splits "<event-id>/<key-or-prefix>" into the event
// identifier and the remaining key or prefix.
func splitInputAddress(address string) (event, rest string, err error) {
	event, rest, _ = strings.Cut(address, "/")
	if event == "" {
		return "", "", errors.New("input identifier required")
	}
	return event, rest, nil
}

// eventPath addresses one input attachment: event is the manifest event's
// plain decimal ordinal (not encoded), key is base64url like the objects key.
func eventPath(event, key string) string {
	return "/" + event + "/" + encodeKey(key)
}

func (c resourceClient) getInputAttachment(ctx context.Context, event, key, local string, offset, length int64) error {
	return c.fetchToLocal(ctx, eventPath(event, key), event+"/"+key, local, offset, length)
}
func (c resourceClient) getInputArchive(ctx context.Context, event, key, destination string, limits archive.Limits) error {
	return c.extractArchive(ctx, eventPath(event, key), event+"/"+key, destination, limits)
}

type inputOptions struct {
	recursive, extract, ignoreMissing bool
	cursor                            string
	offset, length                    int64
	limits                            archive.Limits
}

// inputCommand lists files from the manifest or downloads one attachment.
// errs receives notices such as a skipped attachment.
func inputCommand(ctx context.Context, h *host, verb, address string, positional []string, opts inputOptions, out, errs io.Writer) error {
	event, key, err := splitInputAddress(address)
	if err != nil {
		return err
	}
	client := resourceClient{host: h, endpoint: "input"}
	switch verb {
	case "list":
		if opts.cursor != "" {
			return errors.New("input list has no pagination cursor: an event's files are already complete")
		}
		manifest, err := fetchInputManifest(ctx, h)
		if err != nil {
			return err
		}
		found, err := findInputEvent(manifest, event)
		if err != nil {
			return err
		}
		delimiter := "/"
		if opts.recursive {
			delimiter = ""
		}
		return json.NewEncoder(out).Encode(filterByPrefix(found.Files, key, delimiter))
	case "get":
		if opts.extract {
			if opts.recursive || opts.offset != 0 || opts.length != -1 {
				return errors.New("--extract cannot be combined with --recursive or byte ranges")
			}
			if positional[1] == "-" {
				return errors.New("--extract requires a destination directory")
			}
			err := client.getInputArchive(ctx, event, key, positional[1], opts.limits)
			return handleMissingResource(err, "input", address, "attachment", opts.ignoreMissing, errs)
		}
		if opts.recursive {
			return errors.New("input get does not support --recursive; use input list to enumerate an event's files and get each one")
		}
		err := client.getInputAttachment(ctx, event, key, positional[1], opts.offset, opts.length)
		return handleMissingResource(err, "input", address, "attachment", opts.ignoreMissing, errs)
	}
	return fmt.Errorf("unknown command %q", verb)
}
