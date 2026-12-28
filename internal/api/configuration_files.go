package api

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/archive"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/configfiles"
	"code.kilantis.com/ordos/internal/definitions/folder"
	"github.com/danielgtaylor/huma/v2"
)

// maxConfigurationBytes bounds a sync request: its files, archive and values.
// JSON escaping can expand 8 MiB of configuration text to 48 MiB.
const maxConfigurationBytes = 64 << 20

// ConfigurationSync brings the project's configuration to the values of
// configuration files.
type ConfigurationSync struct {
	ExpectedRevision string            `json:"expectedRevision,omitempty" doc:"Revision returned by the preview; a changed configuration is refused with 409 before any writes."`
	Files            map[string]string `json:"files,omitempty" doc:"Configuration files by name; their type field gives their subject."`
	Archive          []byte            `json:"archive,omitempty" doc:"A ZIP or gzip-compressed tar archive whose top-level .yaml, .yml and .json files are configuration files, read in addition to files."`
	Environment      map[string]string `json:"environment,omitempty" doc:"Values of the environment variables entries read, by name."`
	EnvFile          string            `json:"envFile,omitempty" doc:"NAME=value lines, as in a .env file, taking precedence over environment."`
	Attachments      map[string]string `json:"attachments,omitempty" doc:"Contents of the files {file: path} entries read, by the path as written."`
	Replace          bool              `json:"replace,omitempty" doc:"Make each selected subject exactly what its file declares: remove the entries it does not declare and reset its undeclared settings to their defaults."`
	Ignore           []string          `json:"ignore,omitempty" maxItems:"1000" doc:"Subjects, or subject/name entries and subject/dotted.path settings, left unchanged, also with replace."`
	DryRun           bool              `json:"dryRun,omitempty" doc:"Report the changes without making them."`
}

// ConfigurationChange is one entry or setting a sync reports.
type ConfigurationChange configfiles.Change

// ConfigurationMissing is a declared entry a sync found no value for.
type ConfigurationMissing configfiles.Missing

// ConfigurationSyncResult lists the changes of a sync and the values it
// lacks.
type ConfigurationSyncResult struct {
	Revision string                 `json:"revision" doc:"Revision of the selected subjects before application. Send it as expectedRevision to confirm a preview."`
	Changes  []ConfigurationChange  `json:"changes"`
	Missing  []ConfigurationMissing `json:"missing" doc:"Declared entries whose value was found neither in the request nor in ordos. Nothing is applied while one is missing."`
	Applied  bool                   `json:"applied" doc:"The changes were made: false for a dry run or when values are missing."`
}

type configurationFilesInput struct {
	Subject []string `query:"subject" doc:"Subjects to write: parameters, secrets, registries, prices, execution, indexing or audit; all when absent."`
}

type configurationFilesOutput struct {
	Body struct {
		Files map[string]string `json:"files" doc:"Configuration files by name."`
	}
}

type configurationSyncInput struct{ Body ConfigurationSync }
type configurationSyncOutput struct{ Body ConfigurationSyncResult }

var configurationZip = map[string]*huma.Response{"200": {
	Description: "The configuration files as a ZIP archive.",
	Content:     map[string]*huma.MediaType{"application/zip": {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
}}

func (s *Server) mountConfigurationFiles(group huma.API) {
	mountAuthenticated(group, huma.Operation{
		OperationID: "read-configuration-files", Summary: "Read the configuration as files",
		Description: "Write project parameters with their values, secret names, registries without their passwords, model prices and runtime settings as the configuration files a sync reads. Each subject requires the permission that lists it; parameters also require parameters.get.",
		Method:      http.MethodGet, Path: "/configuration/files", Errors: refusals,
	}, s.readConfigurationFiles)
	mountAuthenticated(group, huma.Operation{
		OperationID: "export-configuration", Summary: "Export the configuration as a ZIP archive",
		Description: "The configuration files of every subject, as in /configuration/files, in one ZIP archive.",
		Method:      http.MethodGet, Path: "/configuration:export", Errors: refusals, Responses: configurationZip,
	}, s.exportConfiguration)
	mountAuthenticated(group, huma.Operation{
		OperationID: "sync-configuration", Summary: "Synchronize the configuration with files",
		Description: "Give each entry and setting the files declare its declared value; others stay unchanged unless replace is set. A secret or registry password is read from the request's values and sent each time it is found; without a value, an entry ordos has is kept, and one it lacks is reported missing, in which case nothing changes. " +
			"Every subject a file selects requires its read permission, and the changes require the matching update or delete permission. Send the preview revision as expectedRevision to refuse concurrent changes before applying.",
		Method: http.MethodPost, Path: "/configuration:sync", MaxBodyBytes: maxConfigurationBytes, Errors: refusals,
	}, s.syncConfiguration)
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
	// Files and revisions cover the entire subject, even for a partial sync.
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
			return nil, Refusef(InvalidArgument, "subject %q: want parameters, secrets, registries, prices, execution, indexing or audit", cutForMessage(subject))
		}
	}
	selected := subjects
	if len(selected) == 0 {
		for _, one := range configfiles.Subjects {
			selected = append(selected, one.Kind)
		}
	}
	if err := s.authorizeConfiguration(ctx, selected, nil); err != nil {
		return nil, err
	}
	documents, err := configfiles.Documents(ctx, s.configurationStore(), selected)
	var problems *configfiles.Error
	if errors.As(err, &problems) {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the configuration", err)
	}
	return documents, nil
}

func (s *Server) readConfigurationFiles(ctx context.Context, in *configurationFilesInput) (*configurationFilesOutput, error) {
	documents, err := s.configurationDocuments(ctx, in.Subject)
	if err != nil {
		return nil, err
	}
	out := &configurationFilesOutput{}
	out.Body.Files = map[string]string{}
	for name, content := range documents {
		out.Body.Files[name] = string(content)
	}
	return out, nil
}

func (s *Server) exportConfiguration(ctx context.Context, _ *struct{}) (*huma.StreamResponse, error) {
	documents, err := s.configurationDocuments(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &huma.StreamResponse{Body: func(out huma.Context) {
		out.SetHeader("Content-Type", "application/zip")
		out.SetHeader("Content-Disposition", `attachment; filename="configuration.zip"`)
		out.SetHeader("Cache-Control", "no-store")
		out.SetStatus(http.StatusOK)
		written := zip.NewWriter(out.BodyWriter())
		for _, name := range slices.Sorted(maps.Keys(documents)) {
			entry, err := written.Create(name)
			if err == nil {
				_, err = entry.Write(documents[name])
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

func (s *Server) syncConfiguration(ctx context.Context, in *configurationSyncInput) (*configurationSyncOutput, error) {
	request := in.Body
	if request.DryRun {
		audit.OnlyRead(ctx)
	}
	files := map[string][]byte{}
	for name, content := range request.Files {
		files[name] = []byte(content)
	}
	if len(request.Archive) > 0 {
		read, err := archive.ReadFiles(ctx, request.Archive, archive.Limits{Bytes: configfiles.MaxTotalBytes, Entries: 64})
		if errors.Is(err, archive.ErrLimit) {
			return nil, Refusef(InvalidArgument, "archive: at most 64 entries and %d MiB", configfiles.MaxTotalBytes>>20)
		}
		if err != nil {
			return nil, Refuse(InvalidArgument, "archive: "+err.Error())
		}
		for name, file := range folder.Unwrap(read) {
			extension := strings.ToLower(path.Ext(name))
			if strings.Contains(name, "/") || strings.HasPrefix(name, ".") || (extension != ".yaml" && extension != ".yml" && extension != ".json") {
				continue
			}
			if _, twice := files[name]; twice {
				return nil, Refusef(InvalidArgument, "%s is both a file and in the archive", cutForMessage(name))
			}
			files[name] = file.Data
		}
	}
	if len(files) == 0 {
		return nil, Refuse(InvalidArgument, "give configuration files or an archive of them")
	}
	ignored, err := configfiles.ParseIgnore(request.Ignore)
	if err != nil {
		return nil, Refuse(InvalidArgument, "ignore: "+err.Error())
	}
	environment := map[string]string{}
	maps.Copy(environment, request.Environment)
	if request.EnvFile != "" {
		values, err := configfiles.ParseEnv(request.EnvFile)
		if err != nil {
			return nil, Refuse(InvalidArgument, "envFile: "+err.Error())
		}
		maps.Copy(environment, values)
	}
	selected, err := configfiles.Selected(files, ignored)
	var problems *configfiles.Error
	if errors.As(err, &problems) {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read configuration files", err)
	}
	if err := s.authorizeConfiguration(ctx, selected, nil); err != nil {
		return nil, err
	}
	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()
	revision, err := configfiles.Revision(ctx, s.configurationStore(), selected)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read configuration revision", err)
	}
	if request.ExpectedRevision != "" && request.ExpectedRevision != revision {
		return nil, Refuse(Conflict, "configuration changed since the preview; review the changes again")
	}
	caller, _ := CallerOf(ctx)
	plan, err := configfiles.NewPlan(ctx, s.configurationStore(), configfiles.Request{
		Files:   files,
		Values:  configfiles.Values{Environment: environment, Files: request.Attachments},
		Replace: request.Replace,
		Ignore:  ignored,
		Actor:   caller.ID,
	})
	if errors.As(err, &problems) {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "plan the configuration sync", err)
	}
	out := &configurationSyncOutput{Body: ConfigurationSyncResult{Revision: revision, Changes: []ConfigurationChange{}, Missing: []ConfigurationMissing{}}}
	for _, change := range plan.Changes {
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
		if errors.Is(err, access.ErrParameterInUse) {
			return nil, s.parameterError(ctx, err)
		}
		return nil, translateError(ctx, s.opts.Log, fmt.Sprintf("apply the configuration of %s", strings.Join(selected, ", ")), err)
	}
	out.Body.Applied = true
	return out, nil
}
