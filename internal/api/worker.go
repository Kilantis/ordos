package api

import "context"

// workerMediaType serves raw executable bytes for container bootstrap scripts.
const workerMediaType = "application/octet-stream"

// workerInput validates architecture syntax, excluding paths. The Workers port
// determines which architectures are available in this build.
type workerInput struct {
	Arch string `path:"arch" pattern:"^[a-z0-9-]+$" maxLength:"32" doc:"Container architecture. Unsupported values return an error listing available worker architectures."`
}

// workerOutput sets a binary media type to avoid JSON encoding of byte content.
type workerOutput struct {
	ContentType  string `header:"Content-Type"`
	CacheControl string `header:"Cache-Control"`
	Body         []byte
}

// readWorker serves a public worker binary before the worker starts.
// The port returns shared immutable bytes, avoiding a binary copy per request.
func (s *Server) readWorker(ctx context.Context, in *workerInput) (*workerOutput, error) {
	binary, err := s.opts.Workers.ReadWorker(ctx, in.Arch)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the worker", err)
	}
	return &workerOutput{ContentType: workerMediaType, CacheControl: "no-cache", Body: binary}, nil
}
