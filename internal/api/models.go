package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/execution"
	"github.com/danielgtaylor/huma/v2"
)

type ModelPrices interface {
	PutModelPrice(context.Context, execution.ModelPrice, bool) error
	GetModelPrice(context.Context, string) (execution.ModelPrice, error)
	DeleteModelPrice(context.Context, string) error
	ListModelPrices(context.Context, string, int) ([]execution.ModelPrice, error)
}

// ModelNameInput binds the {name} path segment of the /models routes. A model
// name is opaque and may contain "/" and arbitrary UTF-8, so the path carries
// its base64url (RFC 4648 §5, unpadded) encoding, the same encoding object
// keys use to stay a single ordinary path segment.
type ModelNameInput struct {
	Name string `path:"name" doc:"The model name, base64url-encoded (RFC 4648 §5, unpadded)."`
}

func decodeModelName(encoded string) (string, error) {
	raw, err := cursorEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		return "", Refusef(InvalidArgument, "field name: invalid base64url encoding %q", cutForMessage(encoded))
	}
	return string(raw), nil
}

type priceInput struct {
	ModelNameInput
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         execution.ModelPrice
}
type pricesQuery struct {
	After string `query:"after"`
	Limit int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
}
type deletePriceInput struct {
	ModelNameInput
	IfMatch string `header:"If-Match"`
}

type priceOutput struct {
	ETag string `header:"ETag"`
	Body execution.ModelPrice
}

type ListedModelPrice struct {
	execution.ModelPrice
	ETag string `json:"etag"`
}

func priceTag(price execution.ModelPrice) string {
	data, _ := json.Marshal(price)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// checkPrice refuses a tariff that changed since the caller read it, or that a
// creation would replace. Both tariff routes and configuration imports hold configurationMu through the write.
func (s *Server) checkPrice(ctx context.Context, name, match, none string, allowMissing bool) error {
	create, tag, err := optionalPrecondition(match, none, allowMissing)
	if err != nil || !create && tag == "" {
		return err
	}
	current, err := s.opts.ModelPrices.GetModelPrice(ctx, name)
	var failure *Failure
	missing := errors.As(err, &failure) && failure.ErrorCode == NotFound
	if err != nil && !missing {
		return translateError(ctx, s.opts.Log, "check model tariff", err)
	}
	switch {
	case create && !missing:
		return refusePrecondition(AlreadyExists, "the model already has a tariff")
	case !create && missing:
		return Refuse(NotFound, "the model has no tariff")
	case !create && tag != priceTag(current):
		return refusePrecondition(RevisionConflict, "the model tariff changed since it was read")
	}
	return nil
}

type pricesOutput struct {
	Body struct {
		Items []ListedModelPrice `json:"items"`
		Next  string             `json:"next,omitempty"`
	}
}

func (s *Server) mountModels(group huma.API) {
	if s.opts.ModelPrices == nil {
		return
	}
	mount(group, access.ModelsList, huma.Operation{OperationID: "list-models", Summary: "List current model tariffs", Method: http.MethodGet, Path: "/models", Errors: refusals}, s.listModelPrices)
	mount(group, access.ModelsUpdate, huma.Operation{OperationID: "put-model", Summary: "Create or replace a model tariff", Description: "Fails with 404 unless the model already has a tariff, or allowMissing=true is given to create it. " + conditionalWrite + " Prices are decimal currency units per million tokens. Only future report admissions use the new tariff; retries and history retain the original price. Model names are opaque and may contain provider prefixes or slashes, so the path carries the name base64url-encoded.", Method: http.MethodPut, Path: "/models/{name}", Errors: conditionalRefusals}, s.putModelPrice)
	mount(group, access.ModelsGet, huma.Operation{OperationID: "read-model", Summary: "Read one model tariff", Method: http.MethodGet, Path: "/models/{name}", Errors: refusals}, s.getModelPrice)
	mount(group, access.ModelsDelete, huma.Operation{OperationID: "delete-model", Summary: "Remove a current tariff without repricing history", Method: http.MethodDelete, Path: "/models/{name}", DefaultStatus: http.StatusNoContent, Errors: conditionalRefusals}, s.deleteModelPrice)
}
func (s *Server) putModelPrice(ctx context.Context, in *priceInput) (*priceOutput, error) {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	name, err := decodeModelName(in.Name)
	if err != nil {
		return nil, err
	}
	if in.Body.Model != "" && in.Body.Model != name {
		return nil, Refuse(InvalidArgument, "field model: must match the path")
	}
	in.Body.Model = name
	if err := in.Body.Check(); err != nil {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if err := s.checkPrice(ctx, name, in.IfMatch, in.IfNoneMatch, in.AllowMissing); err != nil {
		return nil, err
	}
	if err := s.opts.ModelPrices.PutModelPrice(ctx, in.Body, in.AllowMissing); err != nil {
		return nil, translateError(ctx, s.opts.Log, "save model tariff", err)
	}
	return &priceOutput{ETag: strconv.Quote(priceTag(in.Body)), Body: in.Body}, nil
}
func (s *Server) getModelPrice(ctx context.Context, in *ModelNameInput) (*priceOutput, error) {
	name, err := decodeModelName(in.Name)
	if err != nil {
		return nil, err
	}
	price, err := s.opts.ModelPrices.GetModelPrice(ctx, name)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read model tariff", err)
	}
	return &priceOutput{ETag: strconv.Quote(priceTag(price)), Body: price}, nil
}
func (s *Server) deleteModelPrice(ctx context.Context, in *deletePriceInput) (*emptyResponse, error) {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	name, err := decodeModelName(in.Name)
	if err != nil {
		return nil, err
	}
	if err := s.checkPrice(ctx, name, in.IfMatch, "", false); err != nil {
		return nil, err
	}
	if err := s.opts.ModelPrices.DeleteModelPrice(ctx, name); err != nil {
		return nil, translateError(ctx, s.opts.Log, "delete model tariff", err)
	}
	return &emptyResponse{}, nil
}
func (s *Server) listModelPrices(ctx context.Context, in *pricesQuery) (*pricesOutput, error) {
	prices, err := s.opts.ModelPrices.ListModelPrices(ctx, in.After, in.Limit)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "list model tariffs", err)
	}
	out := &pricesOutput{}
	out.Body.Items = make([]ListedModelPrice, len(prices))
	for i, price := range prices {
		out.Body.Items[i] = ListedModelPrice{ModelPrice: price, ETag: priceTag(price)}
	}
	if len(prices) == in.Limit {
		out.Body.Next = prices[len(prices)-1].Model
	}
	return out, nil
}
