package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"github.com/danielgtaylor/huma/v2"
)

// Input is one item a run or a step starts from: an event that started the run,
// or what a finished step produced.
type Input struct {
	ID     string           `json:"id"`
	Name   string           `json:"name" doc:"The event's, the output's or the action's name."`
	At     time.Time        `json:"at"`
	Origin Origin           `json:"origin"`
	Data   JSONValue        `json:"data,omitempty" doc:"Inline content: its value when it is JSON, a string otherwise."`
	Files  []objects.Object `json:"files" doc:"Files to read with the item's ID."`
	// Removed is true for what an output held before the lifecycle deleted it.
	Removed bool `json:"removed,omitempty" doc:"The project's lifecycle deleted the content of this output."`
}

// Origin tells where an item comes from: the source of an event, or the job
// that produced an output or an action.
type Origin struct {
	EventSource
	Job    string `json:"job,omitempty" doc:"The job that produced an output or an action."`
	JobRun string `json:"jobRun,omitempty" doc:"The execution of that job."`
}

// The kinds of the origins that are not events.
const (
	FromOutput = "output"
	FromAction = "action"
)

// JSONValue is any JSON value, kept as it was written.
type JSONValue json.RawMessage

func (v JSONValue) MarshalJSON() ([]byte, error) { return json.RawMessage(v).MarshalJSON() }

func (v *JSONValue) UnmarshalJSON(data []byte) error {
	return (*json.RawMessage)(v).UnmarshalJSON(data)
}

func (JSONValue) Schema(huma.Registry) *huma.Schema { return &huma.Schema{} }

// InlineData returns content as an item carries it: its value when it is JSON,
// a string otherwise.
func InlineData(content string) JSONValue {
	if content == "" {
		return nil
	}
	if json.Valid([]byte(content)) {
		return JSONValue(content)
	}
	encoded, _ := json.Marshal(content)
	return encoded
}

// Output is an item one of the run's jobs added.
type Output struct {
	Input
	State string `json:"state" enum:"available,pending,discarded,unretained,removed" doc:"available is an input of the later steps. pending waits for its job to succeed, and discarded is what a job that did not succeed left. unretained was added without the job's access granting it. removed was available until the lifecycle deleted its content."`
}

const (
	OutputAvailable  = "available"
	OutputPending    = "pending"
	OutputDiscarded  = "discarded"
	OutputUnretained = "unretained"
	OutputRemoved    = "removed"
)

// NewOutput is an item a job adds.
type NewOutput struct {
	ID   string    `json:"id" minLength:"32" maxLength:"32" doc:"32 lowercase hexadecimal digits the job chooses. Send the item's files under this ID first. Adding the same item again changes nothing."`
	Name string    `json:"name" minLength:"1" maxLength:"200"`
	Data JSONValue `json:"data,omitempty" doc:"Any JSON value, up to 64 KiB."`
}

type inputList struct {
	Items []Input `json:"items"`
}

type outputList struct {
	Items []Output `json:"items"`
}

func (s *Server) mountRunInputs(group huma.API) {
	if s.opts.Files == nil {
		return
	}
	mount(group, access.RunsGet, huma.Operation{
		OperationID: "read-run-input", Method: http.MethodGet, Path: "/runs/{run}/input", Errors: refusals,
		Summary: "Read what started a run", Description: "The events that started the run and, when another run's step handed over to it, what that step produced.",
	}, func(ctx context.Context, in *runInput) (*bodyOutput[inputList], error) {
		items, err := s.opts.Files.RunInputs(ctx, in.Run)
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		return body(inputList{Items: items}), nil
	})
	mount(group, access.RunsGet, huma.Operation{
		OperationID: "read-run-outputs", Method: http.MethodGet, Path: "/runs/{run}/outputs", Errors: refusals,
		Summary: "Read what a run's jobs added for the later steps", Description: "Oldest first, whatever became of each item.",
	}, func(ctx context.Context, in *runInput) (*bodyOutput[outputList], error) {
		items, err := s.opts.Files.RunOutputs(ctx, in.Run)
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		return body(outputList{Items: items}), nil
	})
}

var outputFiles = fileFamily{kind: OutputFiles, path: "/{jobRun}/outputs/{item}/files", name: "output-files", noun: "file of an output the job adds next", job: true}

func (s *Server) mountJobInputs(group huma.API) {
	if s.opts.Files == nil {
		return
	}
	huma.Register(group, huma.Operation{
		OperationID: "job-read-input", Method: http.MethodGet, Path: "/{jobRun}/input", Errors: refusals,
		Summary: "Read the inputs of the job's step", Description: "The events that started the run, then what the finished steps produced, oldest first. Every attempt of a job reads the same inputs.",
	}, func(ctx context.Context, in *JobRunInput) (*bodyOutput[inputList], error) {
		claims, err := s.jobClaims(ctx, in.JobRunID)
		if err != nil {
			return nil, err
		}
		session, err := s.opts.Files.OpenForJob(ctx, claims, FileSet{Kind: InputFiles}, nil)
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		if !session.Reads {
			return nil, s.refuseFileRead(ctx, session, activity.List, "")
		}
		items, err := s.opts.Files.JobInputs(ctx, claims)
		if err == nil {
			err = session.Files.RecordCall(ctx, activity.List, activity.Retained, session.at(""), "")
		}
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		return body(inputList{Items: items}), nil
	})
	registerFileRoute(group, outputFiles, "", huma.Operation{
		OperationID: "write", Method: http.MethodPut, Path: "/{key}", Summary: "Send a file of an output", RequestBody: binaryRequestBody(), MaxBodyBytes: -1,
		Description: "Send the files of an item, then add it. If-None-Match: * creates the file, and If-Match: * replaces whatever is there.",
	}, func(ctx context.Context, in *FilePutInput) (*fileOutput[fileChange], error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		session, err := s.openFiles(ctx, outputFiles, in.FileRequest, true)
		if err != nil {
			return nil, err
		}
		condition, err := filePrecondition(in.IfMatch, in.IfNoneMatch)
		if err != nil {
			return nil, err
		}
		file, err := s.writeFile(ctx, *in, putUnder(ctx, session, key, objectstore.PutOptions{Condition: condition}))
		if err != nil {
			return nil, err
		}
		return fileChanged(session.Outcome, &file), nil
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-add-output", Method: http.MethodPost, Path: "/{jobRun}/outputs", Errors: refusals,
		Summary: "Add an output for the later steps", Description: "The later steps read it once the job succeeds. Without the grant to write outputs, the item is only recorded in the run's activity.",
	}, func(ctx context.Context, in *struct {
		JobRunInput
		Body NewOutput
	}) (*bodyOutput[outputAdded], error) {
		claims, err := s.jobClaims(ctx, in.JobRunID)
		if err != nil {
			return nil, err
		}
		outcome, err := s.opts.Files.AddOutput(ctx, claims, in.Body)
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		return body(outputAdded{Outcome: outcome}), nil
	})
}

type outputAdded struct {
	Outcome activity.Outcome `json:"outcome" enum:"retained,unretained"`
}
