package settings

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/runner"
	"gopkg.in/yaml.v3"
)

// defaultLockTimeout matches blobstore.Disk's default lock timeout. Five seconds allows
// a stopping server to release its key database while bounding startup delay
// when another server still owns it; it is a policy choice, not a lock guarantee.
const defaultLockTimeout = 5 * time.Second

// defaultSquoPrefix holds the squo database's objects in the S3 bucket, apart
// from the stored files under resources/.
const defaultSquoPrefix = "database"

// readConfig collects configuration faults for server-level fields and backend
// selection. Components validate their own required connection settings when
// opened, avoiding duplicate rules that could drift apart.
func readConfig(text []byte) (Settings, []Fault) {
	r := &configReader{file: configFile}
	var settings Settings

	node, ok := r.readDocument(text, "configuration", "server settings")
	if !ok {
		return Settings{}, r.faults
	}
	fields := r.readFields(node, "", "a mapping of server settings",
		"listen", "api-url", "worker-api-url", "https", "ignore-certificate", "project-id", "database", "store", "driver", "data-directory", "secrets-file", "initial-admin", "knowledge", "memory", "embedding")

	settings.DataDirectory = r.readText(fields["data-directory"], "data-directory", "a directory path")
	if settings.DataDirectory == "" {
		settings.DataDirectory = "data"
	}
	settings.Knowledge = r.readIndex(fields["knowledge"], "knowledge", settings.DataDirectory)
	settings.Memory = r.readIndex(fields["memory"], "memory", settings.DataDirectory)
	settings.Embedding = r.readEmbedding(fields["embedding"])
	settings.SecretsFile = r.readText(fields["secrets-file"], "secrets-file", "a secrets file path")
	if settings.SecretsFile == "" {
		settings.SecretsFile = "secrets.yaml"
	}
	settings.InitialAdmin = r.readText(fields["initial-admin"], "initial-admin", "an administrator ID")
	if settings.InitialAdmin == "" {
		settings.InitialAdmin = "admin"
	}

	settings.Listen = r.readListen(fields["listen"])
	settings.APIURL = r.readAPIURL(fields["api-url"])
	settings.WorkerAPIURL = r.readWorkerAPIURL(fields["worker-api-url"])
	settings.TLS = r.readTLS(fields["https"])
	if settings.TLS.Enabled {
		if settings.APIURL != "" && strings.HasPrefix(settings.APIURL, "http://") {
			r.refuse("api-url", "an https:// origin, because https is enabled", "an http:// origin")
		}
		if settings.WorkerAPIURL != "" && strings.HasPrefix(settings.WorkerAPIURL, "http://") {
			r.refuse("worker-api-url", "an https:// origin, because https is enabled", "an http:// origin")
		}
	}
	settings.IgnoreCertificate = r.readFlag(fields["ignore-certificate"], "ignore-certificate")
	settings.ProjectID = r.readIdentifier(fields["project-id"], "project-id")

	if blank(fields["database"]) {
		fields["database"] = &yaml.Node{}
		fields["database"].Encode(map[string]any{"sqlite": map[string]string{"path": filepath.Join(settings.DataDirectory, "ordos.db")}})
	}
	if blank(fields["store"]) {
		fields["store"] = &yaml.Node{}
		fields["store"].Encode(map[string]any{"disk": map[string]string{"path": filepath.Join(settings.DataDirectory, "store")}})
	}

	if name, section := r.readOneName(fields["database"], "database", SQLite, Squo); section != nil {
		where := at("database", name)
		switch name {
		case SQLite:
			database := r.readFields(section, where, "a mapping of SQLite settings", "path", "readers", "wait")
			settings.Database = db.Settings{
				Path:    r.readText(database["path"], at(where, "path"), "the SQLite file path"),
				Readers: r.readNumber(database["readers"], at(where, "readers"), "an integer reader connection count"),
				Wait:    r.readText(database["wait"], at(where, "wait"), "the SQLite busy timeout"),
			}
		case Squo:
			database := r.readFields(section, where, "a mapping of squo settings", "path", "prefix", "readers", "wait")
			prefix := r.readText(database["prefix"], at(where, "prefix"), "the database's key prefix in the S3 bucket")
			if prefix == "" {
				prefix = defaultSquoPrefix
			}
			settings.Database = db.Settings{
				Path:    r.readText(database["path"], at(where, "path"), "the squo database directory"),
				Readers: r.readNumber(database["readers"], at(where, "readers"), "an integer reader connection count"),
				Wait:    r.readText(database["wait"], at(where, "wait"), "the squo busy timeout"),
				Squo:    &db.Bucket{Prefix: prefix},
			}
		}
	}

	if name, section := r.readOneName(fields["store"], "store", Disk, S3); section != nil {
		where := at("store", name)
		switch name {
		case Disk:
			disk := r.readFields(section, where, "a mapping of disk storage settings", "path", "wait")
			settings.Store.Disk = &blobstore.Disk{
				Path: r.readText(disk["path"], at(where, "path"), "the storage directory path"),
				Wait: r.readWait(disk["wait"], at(where, "wait")),
			}
		case S3:
			bucket := r.readFields(section, where, "a mapping of S3 settings", "endpoint", "bucket", "region")
			settings.Store.S3 = &blobstore.S3{
				Endpoint: r.readText(bucket["endpoint"], at(where, "endpoint"), "the S3 endpoint URL, including its scheme"),
				Bucket:   r.readText(bucket["bucket"], at(where, "bucket"), "the S3 bucket name"),
				Region:   r.readText(bucket["region"], at(where, "region"), "the S3 region"),
			}
		}
	}

	// squo publishes the database to the store's S3 bucket, under its prefix.
	if settings.Database.Squo != nil {
		if settings.Store.S3 == nil {
			if settings.Store.Disk != nil {
				r.refuse("store", "s3, where database.squo publishes the database", "disk")
			}
		} else {
			settings.Database.Squo.Endpoint = settings.Store.S3.Endpoint
			settings.Database.Squo.Bucket = settings.Store.S3.Bucket
			settings.Database.Squo.Region = settings.Store.S3.Region
		}
	}

	if name, section := r.readOneName(fields["driver"], "driver", runner.Drivers()...); name != "" {
		settings.Driver = Driver{Name: name, Section: r.readSection(section, at("driver", name))}
	}

	return settings, r.faults
}

// required reads a nonempty scalar for fields with no downstream validator.
// It avoids reporting a missing value when a type error already explains it.
func (r *configReader) required(node *yaml.Node, where, want string) string {
	before := len(r.faults)
	value := r.readText(node, where, want)
	if value == "" && len(r.faults) == before {
		r.refuse(where, want, "nothing")
	}
	return value
}

// readIdentifier validates ordos label's syntax at its configuration
// field. The runner rejects an omitted ID when opened. Projects sharing a
// runtime need distinct IDs to avoid reconciling each other's containers.
func (r *configReader) readIdentifier(node *yaml.Node, where string) string {
	want := "at most " + strconv.Itoa(maxIdentifierLetters) + " ASCII letters"
	before := len(r.faults)
	identifier := r.readText(node, where, want)
	if len(r.faults) > before || identifier == "" {
		return identifier
	}
	if !isIdentifier(identifier) {
		r.refuse(where, want, quote(identifier))
		return ""
	}
	return identifier
}

// isIdentifier accepts a short ASCII-letter label. Drivers enforce any
// additional naming restrictions, such as lowercase letters for Kubernetes.
func isIdentifier(identifier string) bool {
	if len(identifier) > maxIdentifierLetters {
		return false
	}
	for index := 0; index < len(identifier); index++ {
		if letter := identifier[index]; !(letter >= 'a' && letter <= 'z' || letter >= 'A' && letter <= 'Z') {
			return false
		}
	}
	return true
}

// maxIdentifierLetters reserves container-name space for the remaining identity
// fields. Six letters is the application's naming budget, not a runtime limit
// on project labels alone.
const maxIdentifierLetters = 6

// readAPIURL selects the required origin for public access and, absent
// worker-api-url, worker connections.
func (r *configReader) readAPIURL(node *yaml.Node) string {
	before := len(r.faults)
	address := r.required(node, "api-url", "an HTTP or HTTPS URL")
	if len(r.faults) != before {
		return ""
	}
	origin, ok := parseOrigin(address)
	if !ok {
		r.refuse("api-url", "an HTTP or HTTPS origin without credentials, path, query or fragment", "invalid URL")
		return ""
	}
	return origin
}

// readWorkerAPIURL selects the optional origin job containers reach this
// server on. Absent, api-url also serves this purpose — the common case, and
// the only one most installations need. A separate value matters when
// containers cannot reach api-url's address, such as a Docker bridge IP on a
// machine whose api-url is a public hostname.
func (r *configReader) readWorkerAPIURL(node *yaml.Node) string {
	address := r.readText(node, "worker-api-url", "an HTTP or HTTPS URL")
	if address == "" {
		return ""
	}
	origin, ok := parseOrigin(address)
	if !ok {
		r.refuse("worker-api-url", "an HTTP or HTTPS origin without credentials, path, query or fragment", "invalid URL")
		return ""
	}
	return origin
}

// parseOrigin normalizes address to a bare scheme://host origin, dropping an
// explicit default port, or reports it unusable.
func parseOrigin(address string) (string, bool) {
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", false
	}
	host := strings.ToLower(parsed.Host)
	if (parsed.Scheme == "http" && parsed.Port() == "80") || (parsed.Scheme == "https" && parsed.Port() == "443") {
		host = strings.ToLower(parsed.Hostname())
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	}
	return parsed.Scheme + "://" + host, true
}

// readTLS accepts a flag or certificate paths; absent means generated HTTPS.
// Certificate files are loaded at startup, relative to the working directory.
func (r *configReader) readTLS(node *yaml.Node) TLS {
	if blank(node) {
		return TLS{Enabled: true}
	}
	if node.Kind == yaml.ScalarNode {
		return TLS{Enabled: r.readFlag(node, "https")}
	}
	fields := r.readFields(node, "https", "true, false, or a mapping of certificate-file and key-file",
		"certificate-file", "key-file")
	cert := r.readText(fields["certificate-file"], "https.certificate-file", "a certificate file path")
	key := r.readText(fields["key-file"], "https.key-file", "a private key file path")
	if (cert == "") != (key == "") {
		r.refuse("https", "certificate-file and key-file provided together", "only one of them")
	}
	return TLS{Enabled: true, CertificateFile: cert, KeyFile: key}
}

// readWait defaults missing and zero values to defaultLockTimeout. The key database
// interprets zero as waiting forever, so this setting cannot express an
// immediate lock attempt and must not pass zero through.
func (r *configReader) readWait(node *yaml.Node, where string) time.Duration {
	wait := r.readDuration(node, where)
	if wait == 0 {
		return defaultLockTimeout
	}
	return wait
}

// readSection serializes the driver's YAML section for driver-specific parsing.
// Missing sections stay nil so the driver can apply its own defaults.
func (r *configReader) readSection(node *yaml.Node, where string) []byte {
	if blank(node) {
		return nil
	}
	section, err := yaml.Marshal(node)
	if err != nil {
		r.refuse(where, "valid driver configuration YAML", err.Error())
		return nil
	}
	return section
}

// readListen accepts a single address or a nonempty list.
func (r *configReader) readListen(node *yaml.Node) []string {
	if node == nil || node.Kind != yaml.SequenceNode {
		address := r.required(node, "listen", "the server listen address")
		if address == "" {
			return nil
		}
		return []string{address}
	}
	if len(node.Content) == 0 {
		r.refuse("listen", "at least one server listen address", "an empty list")
		return nil
	}
	var addresses []string
	seen := make(map[string]bool)
	for i, item := range node.Content {
		where := fmt.Sprintf("listen[%d]", i)
		address := r.required(item, where, "a server listen address")
		if address == "" {
			continue
		}
		if seen[address] {
			r.refuse(where, "a distinct server listen address", address)
			continue
		}
		seen[address] = true
		addresses = append(addresses, address)
	}
	return addresses
}
