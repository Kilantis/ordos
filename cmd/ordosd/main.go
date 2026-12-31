// Command ordosd runs an ordos server. It reads installation settings, connects
// object and workflow components, serves the API and hooks, and reconciles
// scheduled attempts with their containers.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/configuration"
	configurationstore "code.kilantis.com/ordos/internal/configuration/store"
	conversationstore "code.kilantis.com/ordos/internal/conversations/store"
	"code.kilantis.com/ordos/internal/corpus"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/layers"
	"code.kilantis.com/ordos/internal/lifecycle"
	objectcache "code.kilantis.com/ordos/internal/objects/cache"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/outputs"
	"code.kilantis.com/ordos/internal/pages"
	"code.kilantis.com/ordos/internal/reporting"
	repositoryhooks "code.kilantis.com/ordos/internal/repository/hooks"
	"code.kilantis.com/ordos/internal/runner"
	selfteststore "code.kilantis.com/ordos/internal/selftest/store"
	"code.kilantis.com/ordos/internal/settings"
	"code.kilantis.com/ordos/internal/tlscerts"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

const usage = `Usage: ordosd [--config FILE]
       ordosd check [--config FILE]
       ordosd recover-admin USER [--config FILE]
       ordosd --version

The default configuration is ./config.yaml. All relative paths use the current
working directory. Startup initializes data and applies migrations.
Recovery uses initial-password from the configured secrets file and revokes sessions.`

// version is set by the build script; plain go builds report dev.
var version = "dev"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println("ordosd " + version)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run dispatches the command. Signal-driven server shutdown is not an error.
func run(args []string) error {
	filename := "config.yaml"
	var positional []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--config":
			i++
			if i == len(args) {
				return errors.New("--config requires a file")
			}
			filename = args[i]
		case strings.HasPrefix(args[i], "--config="):
			filename = strings.TrimPrefix(args[i], "--config=")
		case args[i] == "--help" || args[i] == "-h" || args[i] == "help":
			fmt.Println(usage)
			return nil
		default:
			positional = append(positional, args[i])
		}
	}
	if len(positional) > 0 && positional[0] != "check" && positional[0] != "recover-admin" {
		return errors.New(usage)
	}
	if len(positional) > 0 && ((positional[0] == "check" && len(positional) != 1) || (positional[0] == "recover-admin" && len(positional) != 2)) {
		return errors.New(usage)
	}
	config, err := settings.ReadFile(filename)
	if err != nil {
		return err
	}
	if len(positional) == 1 {
		return nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	unlock, err := lockStartup(config.Database.Path)
	if err != nil {
		return err
	}
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	if len(positional) == 2 {
		return recoverConfigured(ctx, config, positional[1])
	}
	if err := prepareFiles(config); err != nil {
		return err
	}
	// A disconnected log collector must produce a write error, not stop the server.
	signal.Ignore(syscall.SIGPIPE)
	server, err := open(ctx, dir, config, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err != nil {
		return err
	}
	defer server.close()
	if err := server.identities.InitializeAdministrator(ctx, config.InitialAdmin, config.InitialPassword); err != nil {
		return err
	}
	// Publish the reserved definition before serving so its identifier is
	// protected from the first publication onwards, and settle any check the
	// previous process left running.
	if err := server.checker.Prepare(ctx); err != nil {
		return err
	}
	unlock()
	unlock = nil
	return server.serveHTTP(ctx)
}

// server owns backend connections, workflow components and HTTP handlers.
type server struct {
	dir      string
	settings settings.Settings
	log      *slog.Logger

	database *db.Database
	activity *activity.Store
	audit    *audit.Store
	// stdout receives the log records and the audit records the settings send
	// there. It must accept concurrent writes.
	stdout io.Writer
	corpus *corpusstore.Store
	// searchEngine embeds the entries. It is nil in a build without a model.
	searchEngine  *corpus.Engine
	objects       *objectstore.Store
	outputs       *outputs.Store
	conversations *conversationstore.Store
	layers        *layers.Store
	// items finds what the lifecycle rules match.
	items            *lifecycle.Items
	executions       *executionstore.Store
	definitionsStore *definitionsstore.Store
	elementRecords   *elementstore.Store
	store            *blobstore.Store
	cache            *objectcache.Cache
	runner           runner.Runner
	identities       *authstore.Store
	vault            *authstore.Vault
	runtimeSettings  *runtimeSettings
	// tls is the zero value when https is disabled.
	tls tlscerts.Materials

	// stopLifetime cancels container watches before backend connections close.
	stopLifetime context.CancelFunc

	engine   *workflow.Engine[definitions.Job]
	receiver *hooks.Receiver
	launcher *launcher
	api      *api.Server
	// workflows serves operations the engine does not expose: publishing the
	// server's own reserved definitions and removing their runs.
	workflows *workflowstore.Store[definitions.Job]
	checker   *checker

	// archives serializes the publication of log archives with their removal.
	archives sync.Mutex

	// rounds coalesces requests to run the scheduler before its next tick.
	rounds chan struct{}

	// entriesDelivery serializes the delivery of entry changes; a request
	// arriving during one sets entriesDue, so the delivery runs again.
	entriesDelivery sync.Mutex
	entriesDue      atomic.Bool
}

const workflowTablePrefix = "ordos_"

const executionTablePrefix = "ordos_"

func workflowSchema() (string, fs.FS, error) {
	return workflowstore.Schema(workflowTablePrefix)
}

func executionSchema() (string, fs.FS, error) {
	return executionstore.Schema(executionTablePrefix)
}

func definitionsSchema() (string, fs.FS, error)    { return definitionsstore.Schema(workflowTablePrefix) }
func authenticationSchema() (string, fs.FS, error) { return authstore.Schema("ordos_") }
func configurationSchema() (string, fs.FS, error)  { return configurationstore.Schema("ordos_") }
func objectsSchema() (string, fs.FS, error)        { return objectstore.Schema() }
func selftestSchema() (string, fs.FS, error)       { return selfteststore.Schema("ordos_") }

// open connects backends, applies migrations and constructs the server. It
// closes opened connections on failure; callers close a successful result.
func open(ctx context.Context, dir string, config settings.Settings, log *slog.Logger) (*server, error) {
	lifetime, stopLifetime := context.WithCancel(ctx)
	s := &server{dir: dir, settings: config, log: log, stdout: os.Stdout, rounds: make(chan struct{}, 1), stopLifetime: stopLifetime}
	// Public startup passes the process working directory.
	config.Database.Path = under(dir, config.Database.Path)
	database, err := db.Open(ctx, config.Database)
	if err != nil {
		stopLifetime()
		return nil, err
	}
	s.database = database
	if err := migrateInstallation(ctx, database); err != nil {
		s.close()
		return nil, err
	}
	identities, err := authstore.New(database, "ordos_")
	if err != nil {
		s.close()
		return nil, err
	}
	s.identities = identities
	settingsStore, err := configurationstore.New(database, "ordos_")
	if err != nil {
		s.close()
		return nil, err
	}
	operational, err := settingsStore.Get(ctx)
	if err != nil {
		s.close()
		return nil, err
	}
	s.runtimeSettings = &runtimeSettings{store: settingsStore, server: s}
	s.runtimeSettings.current.Store(&operational)
	s.audit = audit.New(database, func() audit.Settings { return s.runtimeSettings.current.Load().Audit }, s.stdout)
	s.vault, err = authstore.NewVault(database, "ordos_", config.MasterKey)
	if err != nil {
		s.close()
		return nil, err
	}
	if err := s.vault.EnsureSigningKey(ctx); err != nil {
		s.close()
		return nil, err
	}
	if err := s.vault.EnsureWorkloadKey(ctx); err != nil {
		s.close()
		return nil, err
	}
	s.executions, err = executionstore.New(database, executionTablePrefix)
	if err != nil {
		s.close()
		return nil, err
	}
	store, err := openStore(ctx, dir, config.Store)
	if err != nil {
		s.close()
		return nil, err
	}
	s.store = store
	initialized, err := identities.Initialized(ctx)
	if err == nil && !initialized {
		err = objectstore.CheckNewCatalog(ctx, store.Files())
	}
	if err != nil {
		s.close()
		return nil, fmt.Errorf("checking project storage: %w", err)
	}
	s.elementRecords, err = elementstore.New(database, workflowTablePrefix)
	if err != nil {
		s.close()
		return nil, err
	}
	s.cache = objectcache.New(store.Files())
	if config.TLS.Enabled {
		hostnames, err := certificateHostnames(config.APIURL, config.WorkerURL())
		if err != nil {
			s.close()
			return nil, err
		}
		materials, err := tlscerts.Load(config.TLS, under(dir, config.DataDirectory), hostnames)
		if err != nil {
			s.close()
			return nil, fmt.Errorf("preparing HTTPS: %w", err)
		}
		s.tls = materials
	}
	// Runtime availability is checked through health probes, allowing the
	// server to start and report a temporarily unavailable runtime.
	runtime, err := runner.Open(config.Driver.Name, config.Driver.Section, config.ProjectID, operational.CleanupTimeout.AsDuration(), log)
	if err != nil {
		s.close()
		return nil, err
	}
	s.runner = runtime

	activeKey, keys, err := s.vault.SigningKeys(ctx)
	if err != nil {
		s.close()
		return nil, err
	}
	signer, err := access.NewKeyring(access.HS256, activeKey, keys)
	if err != nil {
		s.close()
		return nil, err
	}
	guard, err := access.NewGuard(config.APIURL)
	if err != nil {
		s.close()
		return nil, err
	}
	workers, err := loadWorkers()
	if err != nil {
		s.close()
		return nil, err
	}

	files := store.Files()
	s.launcher = &launcher{
		workerDigests:     workers.digests(),
		lifetime:          lifetime,
		runner:            runtime,
		signer:            signer,
		log:               log,
		wake:              s.wake,
		executions:        s.executions,
		logLimit:          s.logLimit,
		configuration:     s.operational,
		vault:             s.vault,
		files:             files,
		server:            config.WorkerURL(),
		ignoreCertificate: config.IgnoreCertificate,
		trustedCA:         string(s.tls.CA),
		watching:          map[string]attemptWatch{},
	}
	workflowStore, err := workflowstore.New[definitions.Job](database, workflowTablePrefix, workflow.QueuePolicy{PriorityInterval: operational.PriorityInterval.AsDuration()})
	if err != nil {
		s.close()
		return nil, err
	}
	settingsStore.SetUpdater(func(ctx context.Context, tx *sql.Tx, next configuration.Settings) error {
		return workflowStore.SetQueuePolicyTx(ctx, tx, workflow.QueuePolicy{PriorityInterval: next.PriorityInterval.AsDuration()})
	})
	s.engine = workflow.New[definitions.Job](s.launcher, workflowStore, operational.WorkflowConfig())
	s.launcher.engine = s.engine
	s.workflows = workflowStore
	s.openContext(files)
	s.launcher.conversations = s.conversations
	reportStore, err := selfteststore.New(database, "ordos_")
	if err != nil {
		s.close()
		return nil, err
	}
	s.checker = &checker{server: s, reports: reportStore}
	s.definitionsStore, err = definitionsstore.New(database, workflowTablePrefix, s.validateDefinitions)
	if err != nil {
		s.close()
		return nil, err
	}
	s.definitionsStore.SetWorkflowPublisher(workflowStore.ReplaceDefinitionsTx)
	s.definitionsStore.SetDraftAssets(draftAssets{objects: s.objects})
	workflowStore.SetDefinitionsVersionReader(s.definitionsStore.CurrentVersionTx)
	s.vault.SetSecretDeleteCheck(s.checkSecretDelete)
	s.vault.SetParameterDeleteCheck(s.checkParameterDelete)
	workflowStore.SetDefinitionsValidator(func(ctx context.Context, tx *sql.Tx) error {
		snapshot, err := s.definitionsStore.SnapshotTx(ctx, tx)
		if err != nil {
			return err
		}
		values, err := s.vault.ResolveSecretsTx(ctx, tx)
		if err != nil {
			return err
		}
		_, err = compileHookEndpoints(snapshot, values)
		if err != nil {
			return err
		}
		return nil
	})
	s.elementRecords.SetTriggers(s.entriesTriggersTx)
	s.elementRecords.SetDeclaredEntries(s.declaredEntriesTx)
	workflowStore.SetRunCapture(s.captureRunTx)
	workflowStore.SetRunInitializer(func(ctx context.Context, tx *sql.Tx, runID string) error {
		captured, err := settingsStore.GetTx(ctx, tx)
		if err != nil {
			return err
		}
		if err = s.executions.CaptureRunContextTx(ctx, tx, runID, captured.Languages); err != nil {
			return err
		}
		if err := s.checkRunReferencesTx(ctx, tx, runID); err != nil {
			return err
		}
		return s.openElementTx(ctx, tx, runID)
	})
	s.receiver = hooks.New(
		&runsPort{engine: s.engine, server: s},
		repositoryhooks.NewStore(database),
	)

	reports, err := reporting.New(database, workflowTablePrefix, executionTablePrefix)
	if err != nil {
		s.close()
		return nil, err
	}
	s.api, err = api.New(api.Options{
		Guard:               guard,
		Signer:              signer,
		Authentication:      identities,
		CLIAccess:           identities,
		Roles:               identities,
		IAMBindings:         identities,
		Federations:         identities,
		Authenticator:       identities,
		Workload:            &workloadPort{Vault: s.vault, server: s, issuer: config.APIURL},
		Settings:            s.runtimeSettings,
		Corpus:              &corpusPort{server: s},
		Files:               &filesPort{server: s},
		Layers:              s.layers,
		Activity:            s.activity,
		Audit:               s.audit,
		Conversations:       &conversationsPort{Store: s.conversations, server: s},
		Lifecycle:           s.items,
		Cache:               &cachePort{server: s},
		Secrets:             s.vault,
		Parameters:          s.vault,
		CredentialUses:      s,
		Registries:          s.vault,
		SigningKeys:         &signingKeysPort{Vault: s.vault, signer: signer},
		WorkloadKeys:        s.vault,
		APIURL:              config.APIURL,
		Engine:              &enginePort{server: s},
		WorkflowDefinitions: &workflowDefinitionsPort{server: s},
		DefinitionsDrafts:   &definitionsPort{server: s},
		Trials:              &trialsPort{server: s},
		Project:             &projectPort{server: s},
		Logs:                &logsPort{server: s},
		TriggerCalls:        &triggerCallsPort{receiver: s.receiver},
		DefinitionsTriggers: s.definitionsStore,
		Health:              &healthPort{server: s},
		CA:                  &caPort{server: s},
		Selftest:            &selftestPort{server: s},
		Jobs:                &jobsPort{server: s},
		Usage:               &usagePort{server: s},
		Reporting:           reports,
		Elements:            &elementsPort{server: s, reports: reports},
		ModelPrices:         &modelPricesPort{store: s.executions},
		Executions:          &executionsPort{server: s},
		Workers:             workers,
		MaxArtifactBytes:    operational.MaxArtifactBytes(),
		ArtifactLimit:       s.artifactLimit,
		FileLabelsLimit:     s.fileLabelsLimit,
		Log:                 log,
	})
	if err != nil {
		s.close()
		return nil, err
	}
	s.api.Mount(hookRealm, http.HandlerFunc(s.receive))

	// Serve the interface and API on the same origin for cookie authentication.
	interfacePages, err := pages.Handler()
	if err != nil {
		s.close()
		return nil, fmt.Errorf("serving the operator interface: %w", err)
	}
	s.api.Mount("/", interfacePages)
	if err := s.startSearchEngine(lifetime); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// close cancels background work, then closes the blob store and database connections.
func (s *server) close() {
	s.stopLifetime()
	if s.searchEngine != nil {
		if err := s.searchEngine.Close(); err != nil {
			s.log.Error("closing the search engine failed", "reason", err)
		}
	}
	if s.store != nil {
		if err := s.store.Close(); err != nil {
			s.log.Error("closing object store failed", "reason", err)
		}
	}
	if s.database != nil {
		if err := s.database.Close(); err != nil {
			s.log.Error("closing database failed", "reason", err)
		}
	}
}

// serveHTTP serves requests and runs scheduling and reconciliation loops.
func (s *server) serveHTTP(ctx context.Context) error {
	listeners, err := listenAll(s.settings.Listen)
	if err != nil {
		return err
	}
	httpServer := &http.Server{Handler: s.api, TLSConfig: s.tls.Config,
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	for _, listener := range listeners {
		s.log.Info("starting HTTP server", "at", listener.Addr().String(),
			"project", s.settings.ProjectID, "https", s.tls.Config != nil)
	}
	loopCtx, stopLoops := context.WithCancel(ctx)
	loopsDone := s.runLoops(loopCtx)
	err = serveListeners(ctx, httpServer, listeners)
	stopLoops()
	<-loopsDone
	return err
}

// openStore selects the configured backend. Settings validates that exactly one
// backend is configured.
func openStore(ctx context.Context, dir string, config settings.Store) (*blobstore.Store, error) {
	switch {
	case config.Disk != nil:
		disk := *config.Disk
		disk.Path = under(dir, disk.Path)
		return blobstore.OnDisk(disk)
	case config.S3 != nil:
		return blobstore.InBucket(ctx, *config.S3)
	}
	return nil, errors.New("store: configure a disk directory or S3 bucket")
}

// under resolves relative paths against dir, preserving empty and absolute paths.
func under(dir, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// apiURLHostname returns the host a generated certificate must cover: the one
// clients actually connect to. Settings already validated api-url's shape, so
// only a parse failure here would indicate a bug in that validation.
func apiURLHostname(apiURL string) (string, error) {
	parsed, err := url.Parse(apiURL)
	if err != nil {
		return "", fmt.Errorf("api-url %q: %w", apiURL, err)
	}
	return parsed.Hostname(), nil
}

// certificateHostnames returns the distinct hosts from both API URLs.
func certificateHostnames(apiURL, workerURL string) ([]string, error) {
	apiHost, err := apiURLHostname(apiURL)
	if err != nil {
		return nil, err
	}
	hostnames := []string{apiHost}
	if workerURL == apiURL {
		return hostnames, nil
	}
	workerHost, err := apiURLHostname(workerURL)
	if err != nil {
		return nil, err
	}
	if workerHost != apiHost {
		hostnames = append(hostnames, workerHost)
	}
	return hostnames, nil
}

// stoppingWait is the HTTP shutdown grace period. This application policy is
// independent of cleanupTimeout, which bounds runtime calls. Deployments need to
// allow enough termination time for this shutdown to complete.
const stoppingWait = 10 * time.Second
