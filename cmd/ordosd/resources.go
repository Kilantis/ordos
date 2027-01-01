package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

// resourcesOf returns the namespace of the resources a job reads: those of its
// run's definitions version, or of the draft a trial runs.
func (s *server) resourcesOf(ctx context.Context, attempt workflow.JobRun[definitions.Job]) (string, error) {
	if attempt.Spec.Element.Type == workflow.TrialElementType {
		return trialAssetsNamespace(attempt.Spec.RunID), nil
	}
	run, err := s.engine.GetRun(ctx, attempt.Spec.RunID)
	return versionAssetsNamespace(run.Spec.DefinitionsVersion), err
}

// Resources collects the files the job declares. Links are left out.
func (p *jobsPort) Resources(ctx context.Context, executionID string) (func(io.Writer) error, error) {
	attempt, err := p.server.runningJob(ctx, access.Job{Execution: executionID})
	if err != nil {
		return nil, err
	}
	namespace, err := p.server.resourcesOf(ctx, attempt)
	if err != nil {
		return nil, err
	}
	declared := make(map[string]objects.Object)
	for _, resource := range attempt.Spec.Job.ResourceFiles {
		prefix, several := protocol.ResourcePrefix(resource)
		if !several {
			file, err := p.server.objects.Head(ctx, objects.Address{Namespace: namespace, Key: resource})
			if err != nil {
				return nil, err
			}
			declared[file.Key] = file
			continue
		}
		files, err := p.server.listFiles(ctx, namespace, prefix)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			declared[file.Key] = file
		}
	}
	return func(out io.Writer) error {
		compressed := gzip.NewWriter(out)
		archive := tar.NewWriter(compressed)
		for _, key := range slices.Sorted(maps.Keys(declared)) {
			if declared[key].Kind == objects.Symlink {
				continue
			}
			if err := p.archiveFile(ctx, archive, objects.Address{Namespace: namespace, Key: key}); err != nil {
				return err
			}
		}
		if err := archive.Close(); err != nil {
			return err
		}
		return compressed.Close()
	}, nil
}

func (p *jobsPort) archiveFile(ctx context.Context, archive *tar.Writer, address objects.Address) error {
	content, file, err := p.server.objects.Open(ctx, address, "", objects.Range{Length: -1})
	if err != nil {
		return err
	}
	defer content.Close()
	if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: address.Key, Size: file.Size, Mode: int64(0o444 | file.Mode&0o111), Format: tar.FormatPAX}); err != nil {
		return err
	}
	_, err = io.Copy(archive, content)
	return err
}
