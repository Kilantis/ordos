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

	"code.kilantis.com/ordos/internal/access"
)

func listFederations(ctx context.Context, c *client, out io.Writer, p *parser) error {
	name := p.flags.String("name", "", "filter federation IDs or display names by `TEXT`")
	after := p.flags.String("after", "", "last federation ID from the previous page")
	limit := p.flags.Int("limit", 50, "maximum federations per page")
	if _, err := p.read(0); err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"federations"}, url.Values{"name": {*name}, "after": {*after}, "limit": {strconv.Itoa(*limit)}}, nil)
}
func showFederation(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return callDefinition(ctx, c, out, http.MethodGet, []string{"federations", named[0]}, nil, nil)
}
func deleteFederation(ctx context.Context, c *client, out io.Writer, p *parser) error {
	named, err := p.read(1)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodDelete, []string{"federations", named[0]}, nil, nil, nil)
}

func createFederation(ctx context.Context, c *client, out io.Writer, p *parser) error {
	name := p.flags.String("name", "", "optional display name")
	issuer := p.flags.String("issuer", "", "HTTPS token issuer `URL`")
	var audiences words
	p.flags.Var(&audiences, "audience", "trusted audience; repeat for multiple")
	discoveryURL := p.flags.String("discovery-url", "", "discovery URL, if not issuer + /.well-known/openid-configuration")
	caBundleFile := p.flags.String("ca-bundle", "", "additional trusted CA certificates from `FILE`")
	subject := p.flags.String("subject", "{{sub}}", "identity `TEMPLATE` over the token's claims")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *issuer == "" || len(audiences) == 0 {
		return &mistyped{err: fmt.Errorf("--issuer and at least one --audience are required")}
	}
	caBundle, err := readCABundleFlag(*caBundleFile)
	if err != nil {
		return err
	}
	body := federationBody{Name: *name, Issuer: *issuer, DiscoveryURL: *discoveryURL, Audiences: []string(audiences), CABundle: caBundle, Attributes: []access.Attribute{}, Subject: access.Subject{Value: *subject}, Enabled: true}
	return callDefinition(ctx, c, out, http.MethodPost, []string{"federations"}, nil, struct {
		ID string `json:"id"`
		federationBody
	}{ID: named[0], federationBody: body})
}

func updateFederation(ctx context.Context, c *client, out io.Writer, p *parser) error {
	name := p.flags.String("name", "", "display `NAME`")
	issuer := p.flags.String("issuer", "", "token issuer `URL`")
	discovery := p.flags.String("discovery-url", "", "discovery `URL`; empty uses the issuer default")
	ca := p.flags.String("ca-bundle", "", "additional trusted CA certificates from `FILE`; empty uses system roots")
	var audiences words
	p.flags.Var(&audiences, "audience", "trusted `AUDIENCE`; repeat to replace the audience list")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	federation, err := readFederation(ctx, c, named[0])
	if err != nil {
		return err
	}
	if p.flagProvided("name") {
		federation.Name = *name
	}
	if p.flagProvided("issuer") {
		federation.Issuer = *issuer
	}
	if p.flagProvided("discovery-url") {
		federation.DiscoveryURL = *discovery
	}
	if p.flagProvided("audience") {
		federation.Audiences = []string(audiences)
	}
	if p.flagProvided("ca-bundle") {
		federation.CABundle, err = readCABundleFlag(*ca)
		if err != nil {
			return err
		}
	}
	return putFederation(ctx, c, out, federation)
}

// federationBody mirrors the server's request/response shape for a federation.
type federationBody struct {
	Name         string             `json:"name,omitempty"`
	Issuer       string             `json:"issuer"`
	DiscoveryURL string             `json:"discoveryURL,omitempty"`
	Audiences    []string           `json:"audiences"`
	CABundle     string             `json:"caBundle,omitempty"`
	Attributes   []access.Attribute `json:"attributes"`
	Subject      access.Subject     `json:"subject"`
	Enabled      bool               `json:"enabled"`
}

func readCABundleFlag(file string) (string, error) {
	if file == "" {
		return "", nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func readFederation(ctx context.Context, c *client, id string) (access.Federation, error) {
	var out access.Federation
	err := c.call(ctx, http.MethodGet, []string{"federations", id}, nil, nil, &out)
	return out, err
}
func putFederation(ctx context.Context, c *client, out io.Writer, f access.Federation) error {
	body := federationBody{Name: f.Name, Issuer: f.Issuer, DiscoveryURL: f.DiscoveryURL, Audiences: f.Audiences, CABundle: f.CABundle, Attributes: f.Attributes, Subject: f.Subject, Enabled: f.Enabled}
	var saved json.RawMessage
	if err := c.callWithHeaders(ctx, http.MethodPut, []string{"federations", f.ID}, nil, body, &saved, matching(f.ETag)); err != nil {
		return err
	}
	return printJSON(out, saved)
}

func federationAttribute(add bool) func(context.Context, *client, io.Writer, *parser) error {
	return func(ctx context.Context, c *client, out io.Writer, p *parser) error {
		name := p.flags.String("name", "", "attribute name")
		value := p.flags.String("value", "", "value `TEMPLATE` over the token's claims, such as {{repository}}:{{ref}}")
		named, err := p.read(1)
		if err != nil {
			return err
		}
		if *name == "" {
			return &mistyped{err: fmt.Errorf("--name is required")}
		}
		federation, err := readFederation(ctx, c, named[0])
		if err != nil {
			return err
		}
		filtered := federation.Attributes[:0]
		for _, a := range federation.Attributes {
			if a.Name != *name {
				filtered = append(filtered, a)
			}
		}
		federation.Attributes = filtered
		if add {
			if *value == "" {
				return &mistyped{err: fmt.Errorf("--value is required")}
			}
			federation.Attributes = append(federation.Attributes, access.Attribute{Name: *name, Value: *value})
		}
		return putFederation(ctx, c, out, federation)
	}
}

func federationSubjectSet(ctx context.Context, c *client, out io.Writer, p *parser) error {
	value := p.flags.String("value", "", "identity `TEMPLATE` over the token's claims, such as {{repository}}:{{ref}}")
	named, err := p.read(1)
	if err != nil {
		return err
	}
	if *value == "" {
		return &mistyped{err: fmt.Errorf("--value is required")}
	}
	federation, err := readFederation(ctx, c, named[0])
	if err != nil {
		return err
	}
	federation.Subject = access.Subject{Value: *value}
	return putFederation(ctx, c, out, federation)
}

func federationEnable(enabled bool) func(context.Context, *client, io.Writer, *parser) error {
	return func(ctx context.Context, c *client, out io.Writer, p *parser) error {
		named, err := p.read(1)
		if err != nil {
			return err
		}
		federation, err := readFederation(ctx, c, named[0])
		if err != nil {
			return err
		}
		federation.Enabled = enabled
		return putFederation(ctx, c, out, federation)
	}
}
