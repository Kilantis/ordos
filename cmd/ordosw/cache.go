package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/cliargs"
	files "code.kilantis.com/ordos/internal/objects/cli"
)

// runCache handles archive uploads and downloads. A cache miss succeeds.
func runCache(ctx context.Context, h *host, args []string, out, errs io.Writer) int {
	if err := cacheCommand(ctx, h, args, out); err != nil {
		fmt.Fprintln(errs, "cache:", err)
		return failureExitCode
	}
	return 0
}

func cacheCommand(ctx context.Context, h *host, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "usage: ordosw cache pull|push <key> --archive <path>")
		return nil
	}
	verb := args[0]
	if verb != "pull" && verb != "push" {
		return fmt.Errorf("unknown command %q; want pull or push", verb)
	}
	f := flag.NewFlagSet("ordosw cache "+verb, flag.ContinueOnError)
	f.SetOutput(out)
	archivePath := f.String("archive", "", "local directory to push from, or extract a pulled archive into")
	var limits archive.Limits
	if verb == "pull" {
		f.Int64Var(&limits.Bytes, "max-extracted-bytes", 1<<30, "maximum expanded archive size in bytes")
		f.IntVar(&limits.Entries, "max-archive-entries", 10000, "maximum archive entries")
	}
	positional, err := cliargs.Parse(f, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(positional) != 1 || positional[0] == "" {
		return fmt.Errorf("%s expects exactly one cache key argument", verb)
	}
	if *archivePath == "" {
		return errors.New("--archive is required")
	}
	key := positional[0]
	if verb == "push" {
		return pushCache(ctx, h, key, *archivePath)
	}
	found, err := pullCache(ctx, h, key, *archivePath, limits)
	if err != nil {
		return err
	}
	if !found {
		fmt.Fprintf(out, "cache miss for %s\n", key)
	}
	return nil
}

// pushCache packs a directory and replaces the cached archive.
func pushCache(ctx context.Context, h *host, key, source string) error {
	file, err := os.CreateTemp("", "ordosw-cache-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	// TMPDIR may be inside source; never pack the archive being written.
	exclude, err := filepath.Abs(file.Name())
	if err != nil {
		file.Close()
		return err
	}
	err = archive.Pack(ctx, file, source, true, exclude)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	info, err := os.Stat(file.Name())
	if err != nil {
		return err
	}
	content, err := os.Open(file.Name())
	if err != nil {
		return err
	}
	defer content.Close()
	// Push must also create entries on a cache miss.
	query := url.Values{"allowMissing": {"true"}}
	request, err := h.newRequest(ctx, http.MethodPut, "cache/"+url.PathEscape(key), query, content)
	if err != nil {
		return err
	}
	request.ContentLength = info.Size()
	request.Header.Set("Content-Type", "application/octet-stream")
	return h.finish(h.send(request))
}

// pullCache extracts a cached archive. A miss leaves the destination untouched.
func pullCache(ctx context.Context, h *host, key, destination string, limits archive.Limits) (found bool, err error) {
	request, err := h.newRequest(ctx, http.MethodGet, "cache/"+url.PathEscape(key), nil, nil)
	if err != nil {
		return false, err
	}
	response, err := h.sendMissable(request)
	if err != nil {
		return false, err
	}
	if response == nil {
		return false, nil
	}
	defer response.Body.Close()
	if err := files.CheckParents(destination); err != nil {
		return false, err
	}
	if err := os.MkdirAll(destination, 0755); err != nil {
		return false, err
	}
	if err := archive.Extract(ctx, response.Body, destination, limits); err != nil {
		return false, err
	}
	return true, nil
}
