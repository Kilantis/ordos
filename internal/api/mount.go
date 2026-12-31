package api

import (
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

// Route declarations keep paths, permissions and response contracts together
// for review of the complete HTTP surface.

// mountUserAPI registers operator routes and role-based authorization.
func (s *Server) mountUserAPI() {
	group := huma.NewGroup(s.api, userRoutes)
	group.UseMiddleware(operatorGuard(s.opts))
	group.UseSimpleModifier(s.operatorSecurity)
	s.mountEntries(group)
	s.mountFiles(group, fileFamilies)
	s.mountRunInputs(group)
	s.mountRunsActivity(group)
	s.mountSettings(group)
	s.mountAudit(group)
	s.mountConversations(group)
	s.mountWorkflowDefinitions(group)
	s.mountDefinitionsTriggers(group)
	s.mountDefinitions(group)
	s.mountTrials(group)
	s.mountTriggerCalls(group)
	s.mountUsage(group)
	s.mountReporting(group)
	s.mountElements(group)
	s.mountModels(group)
	s.mountConfigurationFiles(group)
	s.mountExecutions(group)
	if s.opts.Parameters != nil {
		s.mountParameters(group)
	}

	mount(group, access.RunsCreate, huma.Operation{
		OperationID:   "start-run",
		Summary:       "Start a run",
		Description:   "Start a workflow run for an element. When aggregation is enabled and a matching run is waiting under the same event, merge the event into that run.",
		Method:        http.MethodPost,
		Path:          "/runs",
		DefaultStatus: http.StatusCreated,
		Errors:        refusals,
	}, s.startRun)

	mount(group, access.RunsList, huma.Operation{
		OperationID: "list-runs",
		Summary:     "List runs",
		Description: "Return a page of matching runs. Cursors are bound to the query; changing filters during pagination is rejected to avoid skipped or repeated rows.",
		Method:      http.MethodGet,
		Path:        "/runs",
		Errors:      refusals,
	}, s.listRuns)

	mount(group, access.RunsGet, huma.Operation{
		OperationID: "read-run",
		Summary:     "Read one run",
		Description: "Return a run with its target element, current state, result and transition origins.",
		Method:      http.MethodGet,
		Path:        "/runs/{run}",
		Errors:      refusals,
	}, s.readRun)

	mount(group, access.RunsGet, huma.Operation{
		OperationID: "read-run-events",
		Summary:     "Read a run's engine events",
		Description: "Page engine events oldest-first: run and step entries, transitions, job-run lifecycle, timeouts and operator pause/resume/cancel. Events are separate from current state because they grow throughout execution, and carry no job output.",
		Method:      http.MethodGet,
		Path:        "/runs/{run}/events",
		Errors:      refusals,
	}, s.readEvents)

	mount(group, access.RunsStop, huma.Operation{
		OperationID: "stop-run",
		Summary:     "Stop a run",
		Description: "Cancel an unfinished run and stop its active jobs. Cancelled runs cannot be resumed.",
		Method:      http.MethodPost,
		Path:        "/runs/{run}:stop",
		Errors:      refusals,
	}, s.stopRun)

	mount(group, access.RunsResume, huma.Operation{
		OperationID: "resume-run",
		Summary:     "Resume a run",
		Description: "Resume a paused run without resetting its counters or timestamps.",
		Method:      http.MethodPost,
		Path:        "/runs/{run}:resume",
		Errors:      refusals,
	}, s.resumeRun)

	mount(group, access.RunsPause, huma.Operation{
		OperationID: "pause-run",
		Summary:     "Pause a run",
		Description: "Pause progression while already engaged jobs finish. Resume through the run's resume route.",
		Method:      http.MethodPost,
		Path:        "/runs/{run}:pause",
		Errors:      refusals,
	}, s.pauseRun)

	mount(group, access.RunsStop, huma.Operation{
		OperationID: "stop-step",
		Summary:     "Stop a step",
		Description: "Stop the current step's jobs, cancel queued attempts and suppress retries. The run ends as failed after active jobs stop. A step that is no longer current is unchanged.",
		Method:      http.MethodPost,
		Path:        "/runs/{run}/steps/{step}:stop",
		Errors:      refusals,
	}, s.stopStep)

	mount(group, access.RunsGet, huma.Operation{
		OperationID: "list-run-jobs",
		Summary:     "List a run's job executions",
		Description: "Return one page of job executions in true chronological execution order. Loops and re-entries repeat the same step and job name; each entry carries its own execution ID, its step entry and its attempt number.",
		Method:      http.MethodGet,
		Path:        "/runs/{run}/jobs",
		Errors:      refusals,
	}, s.listRunJobs)

	mount(group, access.RunsJobsLogsGet, huma.Operation{
		OperationID: "read-run-job-log",
		Summary:     "Read a job execution's log",
		Description: "Return job output using record offsets. Read archived content when available; completed jobs whose archiving failed remain readable from database rows. A job execution belonging to another run is not found.",
		Method:      http.MethodGet,
		Path:        "/runs/{run}/jobs/{job}/logs",
		Errors:      refusals,
	}, s.readLog)

	mount(group, access.WorkflowsPause, huma.Operation{
		OperationID: "pause-workflow",
		Summary:     "Pause a workflow",
		Description: "Pause workflow progression while allowing active jobs to finish.",
		Method:      http.MethodPost,
		Path:        "/workflows/{workflow}:pause",
		Errors:      refusals,
	}, s.pauseWorkflow)

	mount(group, access.WorkflowsResume, huma.Operation{
		OperationID: "resume-workflow",
		Summary:     "Resume a workflow",
		Description: "Resume a paused workflow.",
		Method:      http.MethodPost,
		Path:        "/workflows/{workflow}:resume",
		Errors:      refusals,
	}, s.resumeWorkflow)

	mount(group, access.WorkflowsStop, huma.Operation{
		OperationID: "stop-workflow",
		Summary:     "Stop a workflow",
		Description: "Cancel all unfinished runs of the workflow, including queued and paused runs.",
		Method:      http.MethodPost,
		Path:        "/workflows/{workflow}:stop",
		Errors:      refusals,
	}, s.stopWorkflow)

	mount(group, access.ProjectGet, huma.Operation{
		OperationID: "read-project-status",
		Summary:     "Read the project's admission state",
		Description: "Report whether new work is admitted, and how much is running and queued. Standby and resume answer the same body.",
		Method:      http.MethodGet,
		Path:        "/project/status",
		Errors:      refusals,
	}, s.readProjectStatus)

	mount(group, access.ProjectStandby, huma.Operation{
		OperationID: "stand-by",
		Summary:     "Put ordos on standby",
		Description: "Stop admitting new work. Force also stops active work instead of allowing it to finish.",
		Method:      http.MethodPost,
		Path:        "/project:standby",
		Errors:      refusals,
	}, s.standby)

	mount(group, access.ProjectResume, huma.Operation{
		OperationID: "resume-project",
		Summary:     "Resume ordos",
		Description: "Resume admission without resetting counters or timestamps.",
		Method:      http.MethodPost,
		Path:        "/project:resume",
		Errors:      refusals,
	}, s.resumeProject)

	s.mountSelftest(group)

	// Public routes use a separate unguarded group. Monitors require no role,
	// and containers download the public worker binary during bootstrap.
	open := huma.NewGroup(s.api, userRoutes)
	mountOpen(open, huma.Operation{
		OperationID: "read-health",
		Summary:     "Read component health",
		Description: "Return public component names and availability without backend addresses, buckets or paths. Authentication is not required.",
		Method:      http.MethodGet,
		Path:        "/health",
	}, s.readHealth)

	mountOpen(open, huma.Operation{
		OperationID: "read-ca",
		Summary:     "Download the generated root certificate",
		Description: "Return the generated root certificate in PEM format. Return 404 when HTTPS is disabled or an operator-supplied certificate is used. Authentication is not required.",
		Method:      http.MethodGet,
		Path:        "/ca",
		Errors:      []int{http.StatusNotFound},
	}, s.readCA)

	mountOpen(open, huma.Operation{
		OperationID: "read-worker",
		Summary:     "Download the worker binary",
		Description: "Download the installed worker binary for container bootstrap. Unsupported architectures return an error listing supported ones. Authentication is not required.",
		Method:      http.MethodGet,
		Path:        "/workers/{arch}",
		// Declare binary content explicitly so generated clients do not decode
		// executable bytes as a JSON string.
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Worker executable bytes.",
				Content: map[string]*huma.MediaType{
					workerMediaType: {Schema: &huma.Schema{Type: "string", Format: "binary"}},
				},
			},
		},
		Errors: []int{http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusTooManyRequests},
	}, s.readWorker)
}

// mountWorkerAPI registers routes scoped to the execution in the worker's token.
func (s *Server) mountWorkerAPI() {
	s.mountJobTokenRenewal()
	group := huma.NewGroup(s.api, workerRoutes)
	group.UseMiddleware(workerGuard(s.opts))
	group.UseSimpleModifier(func(op *huma.Operation) {
		op.Security = []map[string][]string{{"jobToken": {}}}
	})

	s.mountContext(group)
	s.mountFiles(group, contextFileFamilies)
	s.mountJobInputs(group)
	s.mountJobElements(group)
	s.mountCache(group)
	s.mountJobValues(group)
	s.mountWorkerUsage(group)
	s.mountWorkerConversations(group)
	s.mountWorkerElements(group)
	if s.opts.Workload != nil {
		s.mountIdentityToken(group)
	}
	huma.Register(group, huma.Operation{
		OperationID: "read-job-context", Summary: "Read the captured job context",
		Description: "Return the run, its element and workflow, the languages captured when it was created and what the job may use.",
		Method:      http.MethodGet, Path: "/{jobRun}/context", Errors: refusals,
	}, s.readJobContext)
	huma.Register(group, huma.Operation{
		OperationID: "read-job-brief", Summary: "Read what ordos tells the agents of a job",
		Description: "Return the text that precedes the prompt of each agent command of the job: the project, workflow, step, job and element, the inputs and what the job may use.",
		Method:      http.MethodGet, Path: "/{jobRun}/brief", Errors: refusals,
	}, s.readJobBrief)

	huma.Register(group, huma.Operation{
		OperationID: "read-manifest",
		Summary:     "Read the job manifest",
		Description: "Return commands, artifact declarations, secret files and values to redact. Runtime-local project paths are chosen by the worker rather than the manifest.",
		Method:      http.MethodGet,
		Path:        "/{jobRun}/manifest",
		Metadata:    auditedAs(unaudited),
		Errors:      refusals,
	}, s.readManifest)
	huma.Register(group, huma.Operation{
		OperationID: "read-job-resources",
		Summary:     "Read the resources a job declares",
		Description: "Return one archive of the resources the files of the job name, by key, from the run's definitions version.",
		Method:      http.MethodGet,
		Path:        "/{jobRun}/manifest/resources",
		Metadata:    auditedAs(unaudited),
		Errors:      refusals,
		Responses: map[string]*huma.Response{"200": {
			Description: "A gzip-compressed tar archive.",
			Content:     map[string]*huma.MediaType{"application/gzip": {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
		}},
	}, s.readResources)

	huma.Register(group, huma.Operation{
		OperationID: "send-records",
		Summary:     "Submit job log records",
		Description: "Accept a numbered batch of log records. Retries retain the original batch number so duplicate submissions identify the same stored batch.",
		Method:      http.MethodPost,
		Path:        "/{jobRun}/records",
		Metadata:    auditedAs(unaudited),
		Errors:      refusals,
	}, s.receiveRecords)

	huma.Register(group, huma.Operation{
		OperationID:  "send-action",
		Summary:      "Send step output",
		Description:  "Submit the action, optional next element type and identifier, and output body.",
		Method:       http.MethodPost,
		Path:         "/{jobRun}/output/action",
		MaxBodyBytes: maxActionBytes,
		Errors:       refusals,
	}, s.receiveAction)

	huma.Register(group, huma.Operation{
		OperationID: "send-outcome",
		Summary:     "Report the job outcome",
		Description: "Submit either command exit status or an execution fault, never both. Container exit status alone does not report the commands' result.",
		Method:      http.MethodPost,
		Path:        "/{jobRun}/outcome",
		Metadata:    auditedAs(unaudited),
		Errors:      refusals,
	}, s.receiveOutcome)
}

// refusals declares common error responses for generated clients, including the
// router's 405 for unsupported methods. Huma adds schema-validation 422 and
// internal 500 responses automatically where applicable.
var refusals = []int{
	http.StatusBadRequest,
	http.StatusForbidden,
	http.StatusNotFound,
	http.StatusMethodNotAllowed,
	http.StatusConflict,
	http.StatusTooManyRequests,
}

// conditionalRefusals adds the 412 of a write that can name a version, or
// refuse to replace anything.
var conditionalRefusals = append([]int{http.StatusPreconditionFailed}, refusals...)

// versionedRefusals adds the 428 of a write that must name the version it read.
var versionedRefusals = append([]int{http.StatusPreconditionRequired}, conditionalRefusals...)
