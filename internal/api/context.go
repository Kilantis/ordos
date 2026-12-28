package api

import (
	"context"
	"net/http"

	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/store"
	"github.com/danielgtaylor/huma/v2"
)

// A job reaches memory, knowledge and files through its context: the global
// ones, with the changes of its run's element on top. Its access declares what it
// reads and writes. A read without the grant is refused; a write without it is
// recorded in the run's activity and changes nothing.

// jobEntries is one request of a job to one collection.
type jobEntries struct {
	store  *store.Store
	view   store.View
	reads  bool
	writes func(key string) bool
}

func (s *Server) jobEntries(ctx context.Context, jobRunID string, collection corpus.Collection) (jobEntries, error) {
	claims, err := s.jobClaims(ctx, jobRunID)
	if err != nil {
		return jobEntries{}, err
	}
	entries, captured, err := s.opts.Corpus.JobEntries(ctx, claims)
	if err != nil {
		return jobEntries{}, s.corpusError(ctx, err)
	}
	return grantedEntries(entries, captured, collection), nil
}

func grantedEntries(entries *store.Store, captured corpus.JobContext, collection corpus.Collection) jobEntries {
	granted := captured.Access
	if collection == corpus.Memory {
		return jobEntries{store: entries, reads: granted.ReadsMemory(), writes: func(string) bool { return granted.Write.Memory },
			view: store.View{Collection: collection, Element: captured.Element, Overlay: true}}
	}
	writable := store.View{Prefixes: granted.KnowledgeWrite()}
	read := granted.KnowledgeRead()
	return jobEntries{store: entries, reads: read == nil || len(read) > 0, writes: writable.Covers,
		view: store.View{Collection: collection, Overlay: true, Prefixes: read}}
}

func (j jobEntries) resource() activity.Resource { return activity.Resource(j.view.Collection) }

// refuseJobRead records a call the job may not make.
func (s *Server) refuseJobRead(ctx context.Context, j jobEntries, operation, key, query string) error {
	call := activity.Call{Resource: j.resource(), Operation: operation, Outcome: activity.Refused, Element: j.view.Element, Key: key, Query: query}
	if err := j.store.RecordCall(ctx, call); err != nil {
		return s.corpusError(ctx, err)
	}
	return Refuse(Forbidden, "the job's access does not grant reading this "+string(j.view.Collection))
}

type contextKeyInput struct {
	JobRunInput
	EntryKeyInput
}

type contextListInput struct {
	JobRunInput
	EntryFilter
	PageInput
}

type contextPutInput struct {
	JobRunInput
	EntryKeyInput
	IfMatch     string `header:"If-Match"`
	IfNoneMatch string `header:"If-None-Match"`
	Body        corpus.Document
}

type contextDeleteInput struct {
	JobRunInput
	EntryKeyInput
	IfMatch string `header:"If-Match"`
}

type jobSearchInput struct {
	JobRunInput
	Body struct {
		EntrySearch
		In []corpus.Collection `json:"in,omitempty" enum:"memory,knowledge" doc:"What to search. Omission searches everything the job may read."`
	}
}

// contextChange tells a job what became of its write.
type contextChange struct {
	Outcome activity.Outcome `json:"outcome" enum:"retained,unretained" doc:"unretained means the job's access does not grant this write: it is only recorded in the run's activity."`
	Entry   *corpus.Entry    `json:"entry,omitempty"`
}

func retained(entry corpus.Entry, status int) *corpusOutput[contextChange] {
	seen := entry.ForJob()
	return corpusBody(entry, status, contextChange{Outcome: activity.Retained, Entry: &seen})
}

func outcomeOnly(outcome activity.Outcome) *corpusOutput[contextChange] {
	return &corpusOutput[contextChange]{CacheControl: "no-store", Status: http.StatusOK, Body: contextChange{Outcome: outcome}}
}

// mountContext declares the context routes of memory and knowledge.
func (s *Server) mountContext(group huma.API) {
	for _, family := range []struct {
		collection   corpus.Collection
		noun, change string
	}{
		{corpus.Memory, "memory", "The change belongs to the run's element; global memory stays as it is."},
		{corpus.Knowledge, "knowledge", "The change applies to global knowledge."},
	} {
		collection, base := family.collection, "/{jobRun}/"+string(family.collection)
		huma.Register(group, huma.Operation{
			OperationID: "job-list-" + family.noun, Method: http.MethodGet, Path: base, Errors: refusals, Summary: "List the " + family.noun + " the job sees",
		}, func(ctx context.Context, in *contextListInput) (*bodyOutput[pageOf[corpus.Entry]], error) {
			entries, err := s.jobEntries(ctx, in.JobRunID, collection)
			if err != nil {
				return nil, err
			}
			if !entries.reads {
				return nil, s.refuseJobRead(ctx, entries, activity.List, in.Prefix, "")
			}
			page, err := s.listEntries(ctx, entries.store, entries.view, in.EntryFilter.store(), in.PageInput)
			if err != nil {
				return nil, err
			}
			result := pageOf[corpus.Entry]{Items: []corpus.Entry{}, NextPageToken: page.Next}
			for _, item := range page.Items {
				result.Items = append(result.Items, item.ForJob())
			}
			return body(result), nil
		})
		huma.Register(group, huma.Operation{
			OperationID: "job-read-" + family.noun, Method: http.MethodGet, Path: base + "/{key}", Errors: corpusErrors, Summary: "Read an entry of the " + family.noun + " the job sees",
		}, func(ctx context.Context, in *contextKeyInput) (*corpusOutput[entryContent], error) {
			key, err := in.decode()
			if err != nil {
				return nil, err
			}
			entries, err := s.jobEntries(ctx, in.JobRunID, collection)
			if err != nil {
				return nil, err
			}
			if !entries.reads || !entries.view.Covers(key) {
				return nil, s.refuseJobRead(ctx, entries, activity.Read, key, "")
			}
			content, err := entries.store.Read(ctx, entries.view, key)
			if err != nil {
				return nil, s.corpusError(ctx, err)
			}
			files, err := s.filesOf(ctx, content.Entry)
			if err != nil {
				return nil, err
			}
			return corpusBody(content.Entry, http.StatusOK, entryContent{corpus.Content{Entry: content.ForJob(), Text: content.Text}, files}), nil
		})
		huma.Register(group, huma.Operation{
			OperationID: "job-write-" + family.noun, Method: http.MethodPut, Path: base + "/{key}", Errors: corpusErrors, Summary: "Create or replace an entry of " + family.noun,
			Description: family.change + " If-None-Match: * creates the entry, If-Match with its ETag replaces the version the job read, and If-Match: * replaces whatever is there.",
			Middlewares: huma.Middlewares{s.entryBodyLimit(collection)}, MaxBodyBytes: -1,
		}, func(ctx context.Context, in *contextPutInput) (*corpusOutput[contextChange], error) {
			key, err := in.decode()
			if err != nil {
				return nil, err
			}
			entries, err := s.jobEntries(ctx, in.JobRunID, collection)
			if err != nil {
				return nil, err
			}
			if !entries.writes(key) {
				if err := entries.store.KeepUnretained(ctx, entries.view, key, in.Body); err != nil {
					return nil, s.corpusError(ctx, err)
				}
				return outcomeOnly(activity.Unretained), nil
			}
			condition, err := entryPrecondition(in.IfMatch, in.IfNoneMatch)
			if err != nil {
				return nil, err
			}
			result, err := entries.store.Put(ctx, entries.view, key, in.Body, store.PutOptions{Condition: condition})
			if err != nil {
				return nil, s.corpusError(ctx, err)
			}
			return retained(result.Entry, putStatus(result)), nil
		})
		huma.Register(group, huma.Operation{
			OperationID: "job-delete-" + family.noun, Method: http.MethodDelete, Path: base + "/{key}", Errors: corpusErrors, Summary: "Delete an entry of " + family.noun, Description: family.change,
		}, func(ctx context.Context, in *contextDeleteInput) (*corpusOutput[contextChange], error) {
			key, err := in.decode()
			if err != nil {
				return nil, err
			}
			entries, err := s.jobEntries(ctx, in.JobRunID, collection)
			if err != nil {
				return nil, err
			}
			if err := corpus.CheckKey(key); err != nil {
				return nil, s.corpusError(ctx, err)
			}
			if !entries.writes(key) {
				call := activity.Call{Resource: entries.resource(), Operation: activity.Delete, Outcome: activity.Unretained, Element: entries.view.Element, Key: key}
				if err := entries.store.RecordCall(ctx, call); err != nil {
					return nil, s.corpusError(ctx, err)
				}
				return outcomeOnly(activity.Unretained), nil
			}
			condition, err := entryPrecondition(in.IfMatch, "")
			if err != nil {
				return nil, err
			}
			entry, err := entries.store.Delete(ctx, entries.view, key, condition)
			if err != nil {
				return nil, s.corpusError(ctx, err)
			}
			if !entries.reads || !entries.view.Covers(key) {
				// Deletion metadata includes the previous summary and source.
				return outcomeOnly(activity.Retained), nil
			}
			return retained(entry, http.StatusOK), nil
		})
	}
	huma.Register(group, huma.Operation{
		OperationID: "job-search", Method: http.MethodPost, Path: "/{jobRun}/search", Metadata: auditedAs(audit.Reads), Errors: refusals,
		Summary: "Search the memory and the knowledge the job sees", Description: searchDescription,
	}, s.searchContext)
}

func (s *Server) searchContext(ctx context.Context, in *jobSearchInput) (*bodyOutput[store.SearchResult], error) {
	claims, err := s.jobClaims(ctx, in.JobRunID)
	if err != nil {
		return nil, err
	}
	entries, captured, err := s.opts.Corpus.JobEntries(ctx, claims)
	if err != nil {
		return nil, s.corpusError(ctx, err)
	}
	collections, named := in.Body.In, true
	if len(collections) > 2 || len(collections) == 2 && collections[0] == collections[1] {
		return nil, Refuse(InvalidArgument, "name each collection at most once")
	}
	if len(collections) == 0 {
		collections, named = []corpus.Collection{corpus.Memory, corpus.Knowledge}, false
	}
	var views []store.View
	for i, collection := range collections {
		granted := grantedEntries(entries, captured, collection)
		if granted.reads {
			views = append(views, granted.view)
			continue
		}
		if named || len(views) == 0 && i == len(collections)-1 {
			return nil, s.refuseJobRead(ctx, granted, activity.Search, "", in.Body.Query)
		}
	}
	output, err := s.searchEntries(ctx, entries, in.Body.EntrySearch, views...)
	if err != nil {
		return nil, err
	}
	for i := range output.Body.Matches {
		output.Body.Matches[i].Entry = output.Body.Matches[i].ForJob()
	}
	return output, nil
}
