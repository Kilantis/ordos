package api

import "context"

// caMediaType is the conventional content type for a PEM-encoded certificate.
const caMediaType = "application/x-pem-file"

type caOutput struct {
	ContentType  string `header:"Content-Type"`
	CacheControl string `header:"Cache-Control"`
	Body         []byte
}

// readCA serves the generated root certificate, or 404 when none is configured.
func (s *Server) readCA(ctx context.Context, _ *struct{}) (*caOutput, error) {
	var pem []byte
	var found bool
	if s.opts.CA != nil {
		pem, found = s.opts.CA.Read(ctx)
	}
	if !found {
		return nil, Refuse(NotFound, "this project has no generated root certificate to distribute")
	}
	return &caOutput{ContentType: caMediaType, CacheControl: "no-cache", Body: pem}, nil
}
