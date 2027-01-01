// Package settings reads installation settings from config.yaml and
// secrets.yaml. Runtime policy and managed credentials live in the database.
// Validation reports faults from both files without exposing secret values.
package settings

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
)

// Configuration files are read directly from the chosen working directory.
const (
	configFile  = "config.yaml"
	secretsFile = "secrets.yaml"
)

// Driver names used by server wiring. Validation uses runner.Drivers() as the
// authoritative registry so newly registered drivers are accepted automatically.
const (
	Docker     = "docker"
	Kubernetes = "kubernetes"
)

// Backend names identify separate configuration sections with explicit selection.
const (
	SQLite = "sqlite"
	Squo   = "squo"
	Disk   = "disk"
	S3     = "s3"
)

// Settings contains parsed installation configuration. Components validate their
// backend-specific options and connectivity when opened.
type Settings struct {
	DataDirectory   string
	Embedding       Embedding
	SecretsFile     string
	InitialAdmin    string
	InitialPassword string

	// Listen contains the interface and API listen addresses.
	Listen []string
	// APIURL is the public HTTP(S) origin. Workers use it by default.
	APIURL string
	// WorkerAPIURL optionally gives workers a different server address.
	WorkerAPIURL string
	// IgnoreCertificate disables client verification of the server's TLS
	// certificate, allowing connections to self-signed certificates.
	IgnoreCertificate bool
	// ProjectID labels containers and filters runtime queries. It must be stable
	// across restarts so reconciliation can find the project's existing containers.
	// Kubernetes requires lowercase letters because the ID also names resources.
	ProjectID string
	// MasterKey encrypts managed credentials stored in the database.
	MasterKey []byte
	// Database selects the database engine; db supplies defaults and opens it.
	Database db.Settings
	// Store combines backend configuration with S3 credentials from the secrets
	// file. The backend validates required connection fields when opened.
	Store Store
	// Driver identifies the runtime and its configuration section.
	Driver Driver
	// TLS controls whether ordosd terminates HTTPS on Listen.
	TLS TLS
}

// WorkerURL is where job containers reach this server: WorkerAPIURL when
// configured, otherwise APIURL.
func (s Settings) WorkerURL() string {
	if s.WorkerAPIURL != "" {
		return s.WorkerAPIURL
	}
	return s.APIURL
}

// TLS enables HTTPS with a generated certificate by default. Setting both
// file paths selects an operator-supplied certificate instead.
type TLS struct {
	Enabled         bool
	CertificateFile string
	KeyFile         string
}

// Store selects either local disk or S3-compatible storage. Valid settings
// populate exactly one pointer for blobstore.OnDisk or blobstore.InBucket.
type Store struct {
	Disk *blobstore.Disk
	S3   *blobstore.S3
}

// Driver contains the selected runtime name and its YAML section. Driver-specific
// fields, such as Docker labels or Kubernetes context, are parsed by the driver.
type Driver struct {
	Name    string
	Section []byte
}

// Read loads config.yaml and secrets.yaml from dir and reports validation
// faults from both files together. ReadFile follows the secrets-file setting.
func Read(dir string) (Settings, error) {
	config, err := os.ReadFile(filepath.Join(dir, configFile))
	if err != nil {
		return Settings{}, fmt.Errorf("reading the configuration: %w", err)
	}
	secrets, err := os.ReadFile(filepath.Join(dir, secretsFile))
	if err != nil {
		return Settings{}, fmt.Errorf("reading the secrets: %w", err)
	}
	return read(config, secrets)
}

// ReadFile loads an explicit configuration path. Relative paths use the process cwd.
func ReadFile(filename string) (Settings, error) {
	config, err := os.ReadFile(filename)
	if err != nil {
		return Settings{}, fmt.Errorf("reading configuration: %w", err)
	}
	parsed, faults := readConfig(config)
	if parsed.SecretsFile == "" {
		parsed.SecretsFile = secretsFile
	}
	secrets, err := os.ReadFile(parsed.SecretsFile)
	if err != nil {
		if len(faults) != 0 {
			return Settings{}, &Refusal{Faults: faults}
		}
		return Settings{}, fmt.Errorf("reading secrets: %w", err)
	}
	result, err := withSecrets(parsed, faults, secrets)
	if err != nil {
		return Settings{}, err
	}
	if result.InitialPassword != "" && (len(result.InitialPassword) < 12 || len(result.InitialPassword) > 72) {
		return Settings{}, fmt.Errorf("initial-password must contain 12 to 72 bytes")
	}
	return result, nil
}

// read combines configuration and secrets after validating both documents.
func read(config, secrets []byte) (Settings, error) {
	settings, faults := readConfig(config)
	return withSecrets(settings, faults, secrets)
}

func withSecrets(settings Settings, faults []Fault, secrets []byte) (Settings, error) {
	credentials, more := readSecrets(secrets)
	faults = append(faults, more...)
	if settings.Database.Engine == Squo {
		for _, name := range slices.Sorted(maps.Keys(credentials.databaseOptions)) {
			if _, duplicate := settings.Database.Options[name]; duplicate {
				faults = append(faults, Fault{File: secretsFile, Field: at("database.squo", name), Want: "an option defined in one file", Got: "also set in config.yaml"})
			}
		}
	}
	if len(faults) > 0 {
		return Settings{}, &Refusal{Faults: faults}
	}
	// Disk storage does not need the S3 credentials.
	if settings.Store.S3 != nil {
		settings.Store.S3.AccessKey = credentials.accessKey
		settings.Store.S3.SecretKey = credentials.secretKey
	}
	if settings.Database.Engine == Squo && len(credentials.databaseOptions) > 0 {
		maps.Copy(credentials.databaseOptions, settings.Database.Options)
		settings.Database.Options = credentials.databaseOptions
	}
	settings.MasterKey = credentials.masterKey
	settings.InitialPassword = credentials.initialPassword
	return settings, nil
}
