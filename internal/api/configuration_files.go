package api

import (
	"archive/zip"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/configfiles"
	"code.kilantis.com/ordos/internal/documents"
	"github.com/danielgtaylor/huma/v2"
)

// maxConfigurationBytes bounds a request: its files, archive and values. JSON
// escaping can expand 8 MiB of configuration text to 48 MiB. An uncompressed
// archive is bounded alike.
const maxConfigurationBytes = 64 << 20

// ConfigurationApply brings the project's configuration to the state that
// configuration documents declare.
type ConfigurationApply struct {
	ExpectedRevision string            `json:"expectedRevision,omitempty" doc:"Revision returned by the preview; a changed configuration is refused with 409 before any writes."`
	Files            map[string]string `json:"files,omitempty" doc:"YAML or JSON files by path in their folder. Each holds one or more documents, whose type tells what they declare; definition documents are ignored."`
	Archive          []byte            `json:"archive,omitempty" doc:"A ZIP or gzip-compressed tar archive of a project folder, whose documents are read in addition to files."`
	Environment      map[string]string `json:"environment,omitempty" doc:"Values of the environment variables entries read, by name."`
	EnvFile          string            `json:"envFile,omitempty" doc:"NAME=value lines, as in a .env file, taking precedence over environment."`
	Attachments      map[string]string `json:"attachments,omitempty" doc:"Contents of the files {file: path} entries read, by path in the folder. The archive gives those it holds."`
	Patch            bool              `json:"patch,omitempty" doc:"Change only the fields the documents declare, as a JSON merge patch. Otherwise the settings a document leaves out return to their defaults."`
	Delete           bool              `json:"delete,omitempty" doc:"Delete the entries the documents declare, and return the settings of the types they hold to their defaults. A parameter or a secret still used is kept."`
	DeferDeletes     bool              `json:"deferDeletes,omitempty" doc:"Leave entry deletions for a later request after publication. Return the resulting revision for that request."`
	Prune            bool              `json:"prune,omitempty" doc:"Delete the parameters, secrets, registries and model prices no document declares, among the types the documents hold. A parameter or a secret still used is kept."`
	Prefix           string            `json:"prefix,omitempty" doc:"Limits prune to the entries whose path starts with it, such as secrets/ or parameters/gitlab., whether or not the documents hold that type."`
	Ignore           []string          `json:"ignore,omitempty" maxItems:"1000" doc:"Types, or type/name entries and type/dotted.path settings, left unchanged."`
	DryRun           bool              `json:"dryRun,omitempty" doc:"Report the changes without making them."`
}

// ConfigurationChange is one entry or setting that documents concern.
type ConfigurationChange configfiles.Change

// ConfigurationMissing is a declared entry without a value.
type ConfigurationMissing configfiles.Missing

// ConfigurationResult lists what documents change and the values they lack.
type ConfigurationResult struct {
	Revision string                 `json:"revision" doc:"Revision of the selected subjects before application, or after successful application with deferDeletes. Send it as expectedRevision to confirm a preview."`
	Changes  []ConfigurationChange  `json:"changes"`
	Missing  []ConfigurationMissing `json:"missing" doc:"Declared entries whose value was found neither in the request nor in ordos. Nothing is applied while one is missing."`
	Applied  bool                   `json:"applied" doc:"The changes were made: false for a dry run or when values are missing."`
}

type configurationFilesInput struct {
	Subject []string `query:"subject" doc:"Subjects to write: parameters, secrets, registries, prices, execution, indexing, lifecycle or audit; all when absent."`
}

type configurationFilesOutput struct {
	Body struct {
		Files map[string]string `json:"files" doc:"Configuration files by name."`
	}
}

type configurationApplyInput struct{ Body ConfigurationApply }
type configurationApplyOutput struct{ Body ConfigurationResult }

var configurationZip = map[string]*huma.Response{"200": {
	Description: "The configuration files as a ZIP archive.",
	Content:     map[string]*huma.MediaType{"application/zip": {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
}}

func (s *Server) mountConfigurationFiles(group huma.API) {
	mountAuthenticated(group, huma.Operation{
		OperationID: "read-configuration-files", Summary: "Read the configuration as files",
		Description: "Write project parameters with their values, secret names, registries without their passwords, model prices and runtime settings as the configuration documents that applying reads. Each subject requires the permission that lists it; parameters also require parameters.get.",
		Method:      http.MethodGet, Path: "/configuration/files", Errors: refusals,
	}, s.readConfigurationFiles)
	mountAuthenticated(group, huma.Operation{
		OperationID: "export-configuration", Summary: "Export the configuration as a ZIP archive",
		Description: "The configuration files of every subject, as in /configuration/files, in one ZIP archive.",
		Method:      http.MethodGet, Path: "/configuration:export", Errors: refusals, Responses: configurationZip,
	}, s.exportConfiguration)
	mountAuthenticated(group, huma.Operation{
		OperationID: "apply-configuration", Summary: "Apply configuration documents",
		Description: "Give each entry the documents declare its declared value, and each settings document its declared state; undeclared entries stay unchanged unless prune is set. A secret or registry password is read from the request's values and sent each time it is found; without a value, an entry ordos has is kept, and one it lacks is reported missing, in which case nothing changes. " +
			"Every type the documents hold requires its read permission, and the changes require the matching update or delete permission. Send the preview revision as expectedRevision to refuse concurrent changes before applying.",
		Method: http.MethodPost, Path: "/configuration:apply", MaxBodyBytes: maxConfigurationBytes, Errors: refusals,
	}, s.applyConfiguration)
}

// configurationStore gives the configuration parts this server has; a nil
// part makes its subject unavailable.
func (s *Server) configurationStore() configfiles.Store {
	return configfiles.Store{
		Parameters: s.opts.Parameters,
		Secrets:    s.opts.Secrets,
		Registries: s.opts.Registries,
		Prices:     s.opts.ModelPrices,
		Settings:   s.opts.Settings,
		Uses:       s.opts.CredentialUses,
	}
}

type configurationAccess struct {
	Read   []access.Permission
	Update []access.Permission
	Delete []access.Permission
}

var configurationPermissions = map[string]configurationAccess{
	configfiles.ParametersKind: {Read: []access.Permission{access.ParametersList, access.ParametersGet}, Update: []access.Permission{access.ParametersUpdate}, Delete: []access.Permission{access.ParametersDelete}},
	configfiles.SecretsKind:    {Read: []access.Permission{access.SecretsList}, Update: []access.Permission{access.SecretsUpdate}, Delete: []access.Permission{access.SecretsDelete}},
	configfiles.RegistriesKind: {Read: []access.Permission{access.RegistriesList}, Update: []access.Permission{access.RegistriesUpdate}, Delete: []access.Permission{access.RegistriesDelete}},
	configfiles.PricesKind:     {Read: []access.Permission{access.ModelsList}, Update: []access.Permission{access.ModelsUpdate}, Delete: []access.Permission{access.ModelsDelete}},
	configfiles.ExecutionKind:  {Read: []access.Permission{access.SettingsGet}, Update: []access.Permission{access.SettingsUpdate}, Delete: []access.Permission{access.SettingsUpdate}},
	configfiles.IndexingKind:   {Read: []access.Permission{access.SettingsGet}, Update: []access.Permission{access.SettingsUpdate}, Delete: []access.Permission{access.SettingsUpdate}},
	configfiles.LifecycleKind:  {Read: []access.Permission{access.SettingsGet}, Update: []access.Permission{access.SettingsUpdate}, Delete: []access.Permission{access.SettingsUpdate}},
	configfiles.AuditKind:      {Read: []access.Permission{access.SettingsGet}, Update: []access.Permission{access.SettingsUpdate}, Delete: []access.Permission{access.SettingsUpdate}},
}

// authorizeConfiguration checks the permissions of the subjects read and the
// writes and removals made.
func (s *Server) authorizeConfiguration(ctx context.Context, subjects []string, writes []configfiles.Change) error {
	caller, ok := CallerOf(ctx)
	if !ok {
		return Refuse(Forbidden, "an authenticated caller is required")
	}
	check := func(subject string, permissions []access.Permission, reach access.Condition) error {
		for _, permission := range permissions {
			if err := s.opts.Guard.Check(caller, permission); err != nil {
				return translateError(ctx, s.opts.Log, "authorize configuration "+subject, err)
			}
			if err := allow(ctx, permission, reach); err != nil {
				return err
			}
		}
		return nil
	}
	// Files and revisions cover the entire subject, even when it is partly declared.
	for _, subject := range subjects {
		if err := check(subject, configurationPermissions[subject].Read, access.Condition{}); err != nil {
			return err
		}
	}
	for _, change := range writes {
		wanted := configurationPermissions[change.Subject]
		permissions := wanted.Update
		if change.Change == configfiles.Removed {
			permissions = wanted.Delete
		}
		var reach access.Condition
		if change.Subject == configfiles.ParametersKind {
			reach.Prefix = change.Name
		}
		if err := check(change.Subject, permissions, reach); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) configurationDocuments(ctx context.Context, subjects []string) (map[string][]byte, error) {
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	for _, subject := range subjects {
		if _, known := configurationPermissions[subject]; !known {
			return nil, Refusef(InvalidArgument, "subject %q: want one of %s", cutForMessage(subject), strings.Join(documents.Configuration, ", "))
		}
	}
	if len(subjects) == 0 {
		subjects = documents.Configuration
	}
	if err := s.authorizeConfiguration(ctx, subjects, nil); err != nil {
		return nil, err
	}
	written, err := configfiles.Documents(ctx, s.configurationStore(), subjects)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the configuration", documentsFailure(err))
	}
	return written, nil
}

func (s *Server) readConfigurationFiles(ctx context.Context, in *configurationFilesInput) (*configurationFilesOutput, error) {
	written, err := s.configurationDocuments(ctx, in.Subject)
	if err != nil {
		return nil, err
	}
	out := &configurationFilesOutput{}
	out.Body.Files = map[string]string{}
	for name, content := range written {
		out.Body.Files[name] = string(content)
	}
	return out, nil
}

func (s *Server) exportConfiguration(ctx context.Context, _ *struct{}) (*huma.StreamResponse, error) {
	files, err := s.configurationDocuments(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &huma.StreamResponse{Body: func(out huma.Context) {
		out.SetHeader("Content-Type", "application/zip")
		out.SetHeader("Content-Disposition", `attachment; filename="configuration.zip"`)
		out.SetHeader("Cache-Control", "no-store")
		out.SetStatus(http.StatusOK)
		written := zip.NewWriter(out.BodyWriter())
		for _, name := range slices.Sorted(maps.Keys(files)) {
			entry, err := written.Create(name)
			if err == nil {
				_, err = entry.Write(files[name])
			}
			if err != nil {
				s.opts.Log.Error("write the configuration archive", "error", err)
				panic(http.ErrAbortHandler)
			}
		}
		if err := written.Close(); err != nil {
			s.opts.Log.Error("close the configuration archive", "error", err)
			panic(http.ErrAbortHandler)
		}
	}}, nil
}

// readConfiguration returns the configuration documents of a request and the
// values their entries read.
func (s *Server) readConfiguration(ctx context.Context, request ConfigurationApply) ([]documents.Document, configfiles.Values, error) {
	values := configfiles.Values{Environment: map[string]string{}, Files: map[string]string{}}
	files := map[string][]byte{}
	for name, content := range request.Files {
		files[name] = []byte(content)
	}
	var archived map[string]archive.File
	if len(request.Archive) > 0 {
		read, err := archive.ReadFiles(ctx, request.Archive, archive.Limits{Bytes: maxConfigurationBytes, Entries: MaxImportEntries})
		if errors.Is(err, archive.ErrLimit) {
			return nil, values, Refusef(InvalidArgument, "archive: at most %d entries and %d MiB", MaxImportEntries, maxConfigurationBytes>>20)
		}
		if err != nil {
			return nil, values, Refuse(InvalidArgument, "archive: "+err.Error())
		}
		archived = documents.Unwrap(read)
		for name, file := range archived {
			if _, twice := files[name]; twice {
				return nil, values, Refusef(InvalidArgument, "%s is both a file and in the archive", cutForMessage(name))
			}
			if documents.Named(name) {
				files[name] = file.Data
			}
		}
	}
	found, err := documents.Read(files)
	if err != nil {
		return nil, values, documentsFailure(err)
	}
	found = slices.DeleteFunc(found, func(one documents.Document) bool { return !one.Configuration() })
	if len(found) == 0 && request.Prefix == "" {
		return nil, values, Refuse(InvalidArgument, "give files or an archive holding configuration documents")
	}
	// Count each file once, including mixed files sent by the CLI.
	total := 0
	counted := map[string]bool{}
	for _, doc := range found {
		if !counted[doc.File] {
			total += len(files[doc.File])
			counted[doc.File] = true
		}
	}
	if total > configfiles.MaxTotalBytes {
		return nil, values, Refusef(InvalidArgument, "configuration files exceed %d bytes", configfiles.MaxTotalBytes)
	}
	_, paths, err := configfiles.References(found, documents.Selection{Ignore: request.Ignore})
	if err != nil {
		return nil, values, documentsFailure(err)
	}
	for _, path := range paths {
		if file, held := archived[path]; held {
			values.Files[path] = string(file.Data)
		}
	}
	maps.Copy(values.Files, request.Attachments)
	maps.Copy(values.Environment, request.Environment)
	if request.EnvFile != "" {
		declared, err := configfiles.ParseEnv(request.EnvFile)
		if err != nil {
			return nil, values, Refuse(InvalidArgument, "envFile: "+err.Error())
		}
		maps.Copy(values.Environment, declared)
	}
	return found, values, nil
}

// What visibleUses answers for the users a caller cannot read.
const (
	hiddenDefinitions = "definitions"
	hiddenRuns        = "runs/*"
)

// A configuration reader may lack access to definitions or runs. Keep the
// distinction so the CLI knows which uses can outlive publication.
func visibleUses(caller access.Caller, uses []string) []string {
	definitions := caller.Holds(access.DefinitionsGet) || caller.Holds(access.DefinitionsVersionsGet)
	runs := caller.Allow(access.RunsGet, access.Condition{}) == nil
	var visible []string
	for _, user := range uses {
		if strings.HasPrefix(user, "runs/") {
			if !runs {
				user = hiddenRuns
			}
		} else if !definitions {
			user = hiddenDefinitions
		}
		visible = append(visible, user)
	}
	return slices.Compact(visible)
}

// refuseUsed names one user of the secret or parameter that the caller may read.
func refuseUsed(ctx context.Context, err error) error {
	var used *access.InUseError
	if !errors.As(err, &used) {
		return Refuse(Conflict, err.Error())
	}
	caller, _ := CallerOf(ctx)
	for _, user := range visibleUses(caller, used.Users) {
		if user != hiddenDefinitions && user != hiddenRuns {
			return Refuse(Conflict, used.Reason.Error()+": "+user)
		}
	}
	return Refuse(Conflict, used.Reason.Error())
}

func (s *Server) applyConfiguration(ctx context.Context, in *configurationApplyInput) (*configurationApplyOutput, error) {
	request := in.Body
	if request.DryRun {
		audit.OnlyRead(ctx)
	}
	caller, _ := CallerOf(ctx)
	wanted := configfiles.Request{
		Patch:        request.Patch,
		Delete:       request.Delete,
		DeferDeletes: request.DeferDeletes,
		Selection:    documents.Selection{Prune: request.Prune, Prefix: request.Prefix, Ignore: request.Ignore},
		Actor:        caller.ID,
	}
	if request.Patch && request.Prune {
		return nil, Refuse(InvalidArgument, "patch cannot be combined with prune")
	}
	if request.Delete && (request.Patch || request.Prune) {
		return nil, Refuse(InvalidArgument, "delete applies neither with patch nor with prune")
	}
	err := wanted.Check()
	if err != nil {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if wanted.Documents, wanted.Values, err = s.readConfiguration(ctx, request); err != nil {
		return nil, err
	}
	subjects := wanted.Subjects()
	if err := s.authorizeConfiguration(ctx, subjects, nil); err != nil {
		return nil, err
	}
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	revision, err := configfiles.Revision(ctx, s.configurationStore(), subjects)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read configuration revision", err)
	}
	if request.ExpectedRevision != "" && request.ExpectedRevision != revision {
		return nil, Refuse(Conflict, "configuration changed since the preview; review the changes again")
	}
	plan, err := configfiles.NewPlan(ctx, s.configurationStore(), wanted)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "plan the configuration", documentsFailure(err))
	}
	out := &configurationApplyOutput{Body: ConfigurationResult{Revision: revision, Changes: []ConfigurationChange{}, Missing: []ConfigurationMissing{}}}
	for _, change := range plan.Changes {
		if len(change.UsedBy) > 0 {
			change.UsedBy = visibleUses(caller, change.UsedBy)
		}
		out.Body.Changes = append(out.Body.Changes, ConfigurationChange(change))
	}
	for _, missing := range plan.Missing {
		out.Body.Missing = append(out.Body.Missing, ConfigurationMissing(missing))
	}
	if len(plan.Missing) > 0 {
		audit.OnlyRead(ctx)
	}
	if request.DryRun || len(plan.Missing) > 0 {
		return out, nil
	}
	if err := s.authorizeConfiguration(ctx, nil, plan.Writes()); err != nil {
		return nil, err
	}
	if err := plan.Apply(ctx); err != nil {
		if errors.Is(err, access.ErrSecretInUse) {
			return nil, s.vaultError(ctx, err)
		}
		if errors.Is(err, access.ErrParameterInUse) {
			return nil, s.parameterError(ctx, err)
		}
		return nil, translateError(ctx, s.opts.Log, "apply the configuration of "+strings.Join(subjects, ", "), err)
	}
	if request.DeferDeletes {
		out.Body.Revision, err = configfiles.Revision(ctx, s.configurationStore(), subjects)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "read configuration revision after applying changes", err)
		}
	}
	out.Body.Applied = true
	return out, nil
}
