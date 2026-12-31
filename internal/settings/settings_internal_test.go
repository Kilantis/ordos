package settings

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/blobstore"
	"code.kilantis.com/ordos/internal/db"
)

// HTTPS is disabled for this fixture's HTTP API URL.
const wholeConfig = `
listen: 127.0.0.1:8080
api-url: http://172.17.0.1:8080
https: false
ignore-certificate: true
project-id: acme
database:
  sqlite:
    path: data/ordos.db
    readers: 8
    wait: 5s
store:
  s3:
    endpoint: https://s3.example
    bucket: ordos
    region: eu-west-3
driver:
  docker:
    socket: /var/run/docker.sock
`

const masterKeyValue = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
const wholeSecrets = `master-key: ` + masterKeyValue + `
store:
  s3:
    access-key: an-access-key
    secret-key: a-secret-key
`

func TestRead_InstallationSettings(t *testing.T) {
	got, err := read([]byte(wholeConfig), []byte(wholeSecrets))
	if err != nil {
		t.Fatal(err)
	}
	if (len(got.Listen) != 1 || got.Listen[0] != "127.0.0.1:8080") || got.APIURL != "http://172.17.0.1:8080" || got.WorkerAPIURL != "" || !got.IgnoreCertificate || got.ProjectID != "acme" {
		t.Fatal("server settings were not read")
	}
	if got.WorkerURL() != got.APIURL {
		t.Fatalf("WorkerURL() = %q, want it to default to APIURL", got.WorkerURL())
	}
	if !bytes.Equal(got.MasterKey, make([]byte, 32)) {
		t.Fatal("master key was not decoded")
	}
	if got.Database != (db.Settings{Path: "data/ordos.db", Readers: 8, Wait: "5s"}) {
		t.Fatal(got.Database)
	}
	wantStore := blobstore.S3{Endpoint: "https://s3.example", Bucket: "ordos", Region: "eu-west-3", AccessKey: "an-access-key", SecretKey: "a-secret-key"}
	if got.Store.S3 == nil || *got.Store.S3 != wantStore || got.Store.Disk != nil {
		t.Fatal("incorrect storage settings")
	}
	if got.Driver.Name != Docker || string(got.Driver.Section) != "socket: /var/run/docker.sock\n" {
		t.Fatal(got.Driver)
	}
}

func TestRead_CollectsFaultsFromBothFiles(t *testing.T) {
	_, err := read(nil, nil)
	refused(t, err,
		"config.yaml: field listen: want the server listen address, got nothing",
		"config.yaml: field api-url: want an HTTP or HTTPS URL, got nothing",
		"config.yaml: field driver: want docker or kubernetes, got nothing",
		"secrets.yaml: field master-key: want a nonempty secret value, got nothing")
}

// httpsBase drops wholeConfig's explicit "https: false" and switches api-url
// to https://, so tests of https itself start from a fixture where the
// default (enabled) is internally consistent, rather than the shared
// fixture's proxy-in-front scenario.
func httpsBase(t *testing.T) string {
	t.Helper()
	const line = "https: false\n"
	if !strings.Contains(wholeConfig, line) {
		t.Fatal("wholeConfig no longer contains the expected https line")
	}
	base := strings.Replace(wholeConfig, line, "", 1)
	return strings.Replace(base, "api-url: http://172.17.0.1:8080", "api-url: https://172.17.0.1:8080", 1)
}

func TestReadConfig_HTTPS(t *testing.T) {
	base := httpsBase(t)

	// Omitting https enables it with a generated certificate, matching the
	// default described in docs/configuration.md. base already carries an
	// https:// api-url, required whenever https is enabled.
	got, faults := readConfig([]byte(base))
	assertFaults(t, faults)
	if got.TLS != (TLS{Enabled: true}) {
		t.Fatalf("default https = %+v, want enabled with no configured files", got.TLS)
	}

	got, faults = readConfig([]byte(base + "https: false\n"))
	assertFaults(t, faults)
	if got.TLS != (TLS{Enabled: false}) {
		t.Fatalf("https: false = %+v, want disabled", got.TLS)
	}

	got, faults = readConfig([]byte(base + "https: true\n"))
	assertFaults(t, faults)
	if got.TLS != (TLS{Enabled: true}) {
		t.Fatalf("https: true = %+v, want the same as omitting it", got.TLS)
	}

	got, faults = readConfig([]byte(base + "https:\n  certificate-file: cert.pem\n  key-file: key.pem\n"))
	assertFaults(t, faults)
	if got.TLS != (TLS{Enabled: true, CertificateFile: "cert.pem", KeyFile: "key.pem"}) {
		t.Fatalf("configured https = %+v, want the given files", got.TLS)
	}
}

func TestReadConfig_HTTPSRejectsInvalidFields(t *testing.T) {
	base := httpsBase(t)
	_, faults := readConfig([]byte(base + "https:\n  certificate-file: cert.pem\n"))
	if len(faults) != 1 || faults[0].Field != "https" {
		t.Errorf("certificate without a key: %v", faults)
	}
	_, faults = readConfig([]byte(base + "https:\n  key-file: key.pem\n"))
	if len(faults) != 1 || faults[0].Field != "https" {
		t.Errorf("key without a certificate: %v", faults)
	}
	_, faults = readConfig([]byte(base + "https:\n  unknown-field: x\n"))
	if len(faults) != 1 || faults[0].Field != "https.unknown-field" {
		t.Errorf("unknown https field: %v", faults)
	}
	_, faults = readConfig([]byte(base + "https: [true]\n"))
	if len(faults) != 1 || faults[0].Field != "https" {
		t.Errorf("https as a list: %v", faults)
	}
}

// An http:// api-url cannot be reached once the server only speaks TLS, so
// enabling https without also updating api-url is refused at read time
// rather than left to fail on the first connection.
func TestReadConfig_HTTPSRequiresAnHTTPSOrigin(t *testing.T) {
	const line = "https: false\n"
	if !strings.Contains(wholeConfig, line) {
		t.Fatal("wholeConfig no longer contains the expected https line")
	}
	// Dropping only the disabling line leaves the default (enabled) paired
	// with wholeConfig's http:// origin: exactly the mismatch under test.
	insecureDefault := strings.Replace(wholeConfig, line, "", 1)
	_, faults := readConfig([]byte(insecureDefault))
	if len(faults) != 1 || faults[0].Field != "api-url" {
		t.Fatalf("default https with an http:// origin: %v", faults)
	}

	secure := strings.Replace(insecureDefault, "api-url: http://172.17.0.1:8080", "api-url: https://172.17.0.1:8080", 1)
	_, faults = readConfig([]byte(secure))
	assertFaults(t, faults)

	// wholeConfig itself pairs http:// with an explicit https: false.
	_, faults = readConfig([]byte(wholeConfig))
	assertFaults(t, faults)
}

func TestReadConfig_RejectsRuntimeSettings(t *testing.T) {
	for _, field := range []string{"cleanupTimeout", "at-once", "priority-interval", "grace", "longest-wait", "limits", "artifacts", "logs"} {
		_, faults := readConfig([]byte(wholeConfig + field + ": 1\n"))
		if len(faults) != 1 || faults[0].Field != field {
			t.Errorf("%s: %v", field, faults)
		}
	}
}

func TestReadSecrets_RejectsManagedCredentials(t *testing.T) {
	for _, field := range []string{"job-key", "job-keys", "account", "named", "operators"} {
		_, faults := readSecrets([]byte(wholeSecrets + field + ": private-value\n"))
		if len(faults) != 1 || faults[0].Field != field || strings.Contains(faults[0].Error(), "private-value") {
			t.Errorf("%s: %v", field, faults)
		}
	}
}

func TestReadSecrets_MasterKey(t *testing.T) {
	for _, value := range []string{masterKeyValue, "!!binary " + masterKeyValue} {
		credentials, faults := readSecrets([]byte("master-key: " + value))
		assertFaults(t, faults)
		if !bytes.Equal(credentials.masterKey, make([]byte, 32)) {
			t.Fatal("wrong decoded key")
		}
	}
	for _, value := range []string{"", "aGVsbG8=", "not-base64!", "[private-value]", "!!binary invalid!"} {
		_, faults := readSecrets([]byte("master-key: " + value))
		if len(faults) != 1 || faults[0].Field != "master-key" {
			t.Errorf("master key fault: %v", faults)
		}
	}
}

func TestReadSecrets_ErrorsDoNotExposeValues(t *testing.T) {
	for _, fragment := range []string{"master-key: private-value!", "master-key: [private-value]", "master-key: !!binary private-value", "store: {s3: {secret-key: [private-value]}}", "store: {s3: {secret-key: !!binary private-value}}", "master-key: \"private-value"} {
		_, faults := readSecrets([]byte(fragment))
		if len(faults) == 0 {
			t.Fatal("invalid secret accepted")
		}
		for _, fault := range faults {
			if strings.Contains(fault.Error(), "private-value") {
				t.Fatal("secret exposed in diagnostic")
			}
		}
	}
}

func TestReadSecrets_DecodesStorageBinary(t *testing.T) {
	credentials, faults := readSecrets([]byte("master-key: " + masterKeyValue + "\nstore: {s3: {secret-key: !!binary aGVsbG8=}}"))
	assertFaults(t, faults)
	if credentials.secretKey != "hello" {
		t.Fatal("storage secret not decoded")
	}
}

func TestRead_RejectsSecondDocument(t *testing.T) {
	for _, test := range []struct {
		text string
		read func([]byte) []Fault
	}{
		{wholeConfig, func(b []byte) []Fault { _, f := readConfig(b); return f }},
		{wholeSecrets, func(b []byte) []Fault { _, f := readSecrets(b); return f }},
	} {
		faults := test.read([]byte(test.text + "\n---\nother: ignored\n"))
		if len(faults) != 1 || !strings.Contains(faults[0].Error(), "second document") {
			t.Fatal(faults)
		}
	}
}

func TestReadConfig_RejectsInvalidIdentifier(t *testing.T) {
	for _, name := range []string{"ordos-1", "ak1", "abcdefg"} {
		_, faults := readConfig([]byte(strings.Replace(wholeConfig, "project-id: acme", "project-id: "+name, 1)))
		assertFaults(t, faults, `config.yaml: field project-id: want at most 6 ASCII letters, got "`+name+`"`)
	}
	got, faults := readConfig([]byte(strings.Replace(wholeConfig, "project-id: acme\n", "", 1)))
	assertFaults(t, faults)
	if got.ProjectID != "" {
		t.Fatal("missing ID must be validated by runner")
	}
}

func TestReadConfig_RejectsUnknownAndDuplicateFields(t *testing.T) {
	_, faults := readConfig([]byte(strings.Replace(wholeConfig, "readers: 8", "reader: 8", 1)))
	assertFaults(t, faults, `config.yaml: field database.sqlite.reader: want path, readers or wait, got "reader"`)
	_, faults = readConfig([]byte(wholeConfig + "listen: :9090\n"))
	if len(faults) != 1 || !strings.Contains(faults[0].Error(), "duplicate field") {
		t.Fatal(faults)
	}
}

const s3Config = "store:\n  s3:\n    endpoint: https://s3.example\n    bucket: ordos\n    region: eu-west-3\n"

func storedIn(section string) []byte {
	return []byte(strings.Replace(wholeConfig, s3Config, section, 1))
}

func TestReadConfig_DiskStore(t *testing.T) {
	for _, test := range []struct {
		wait string
		want time.Duration
	}{{"", defaultLockTimeout}, {"    wait: 0s\n", defaultLockTimeout}, {"    wait: 10s\n", 10 * time.Second}} {
		got, err := read(storedIn("store:\n  disk:\n    path: data/store\n"+test.wait), []byte(wholeSecrets))
		if err != nil {
			t.Fatal(err)
		}
		if got.Store.S3 != nil || got.Store.Disk == nil || *got.Store.Disk != (blobstore.Disk{Path: "data/store", Wait: test.want}) {
			t.Fatal(got.Store)
		}
	}
	for _, value := range []string{"30", "-1m"} {
		_, faults := readConfig(storedIn("store:\n  disk:\n    path: data/store\n    wait: " + value + "\n"))
		if len(faults) != 1 || faults[0].Field != "store.disk.wait" {
			t.Fatal(faults)
		}
	}
}

func TestReadConfig_BackendSelection(t *testing.T) {
	for _, test := range []struct{ text, field string }{
		{string(storedIn(s3Config + "  disk: {}\n")), "store"},
		{string(storedIn("store: {gcs: {}}\n")), "store"},
		{strings.Replace(wholeConfig, "  docker:\n", "  docker:\n  kubernetes:\n", 1), "driver"},
		{strings.Replace(wholeConfig, "  docker:", "  podman:", 1), "driver"},
	} {
		_, faults := readConfig([]byte(test.text))
		if len(faults) != 1 || faults[0].Field != test.field {
			t.Fatal(faults)
		}
	}
}

const sqliteConfig = "database:\n  sqlite:\n    path: data/ordos.db\n    readers: 8\n    wait: 5s\n"

func inDatabase(config, section string) []byte {
	return []byte(strings.Replace(config, sqliteConfig, section, 1))
}

// squo takes the S3 store's bucket and credentials, under its own prefix.
func TestRead_SquoDatabase(t *testing.T) {
	bucket := db.Bucket{Endpoint: "https://s3.example", Bucket: "ordos", Region: "eu-west-3", AccessKey: "an-access-key", SecretKey: "a-secret-key"}
	for _, test := range []struct{ prefix, want string }{{"", "database"}, {"    prefix: ordos/db\n", "ordos/db"}} {
		got, err := read(inDatabase(wholeConfig, "database:\n  squo:\n    path: data/ordos-db\n    readers: 4\n    wait: 2s\n"+test.prefix), []byte(wholeSecrets))
		if err != nil {
			t.Fatal(err)
		}
		want := bucket
		want.Prefix = test.want
		if got.Database.Squo == nil || *got.Database.Squo != want {
			t.Fatalf("squo bucket = %+v, want %+v", got.Database.Squo, want)
		}
		got.Database.Squo = nil
		if got.Database != (db.Settings{Path: "data/ordos-db", Readers: 4, Wait: "2s"}) {
			t.Fatal(got.Database)
		}
	}
}

func TestReadConfig_SquoRequiresAnS3Store(t *testing.T) {
	config := string(inDatabase(wholeConfig, "database:\n  squo:\n    path: data/ordos-db\n"))
	_, faults := readConfig([]byte(strings.Replace(config, s3Config, "store:\n  disk:\n    path: data/store\n", 1)))
	assertFaults(t, faults, "config.yaml: field store: want s3, where database.squo publishes the database, got disk")
	_, faults = readConfig([]byte(strings.Replace(config, s3Config, "", 1)))
	assertFaults(t, faults, "config.yaml: field store: want s3, where database.squo publishes the database, got disk")
}

func TestReadConfig_PreservesDriverSection(t *testing.T) {
	got, faults := readConfig([]byte(strings.Replace(wholeConfig, "    socket: /var/run/docker.sock", "    socket: /run/docker.sock\n    labels:\n      owner: ordos", 1)))
	assertFaults(t, faults)
	if string(got.Driver.Section) != "socket: /run/docker.sock\nlabels:\n    owner: ordos\n" {
		t.Fatal(string(got.Driver.Section))
	}
}

func TestReadConfig_SyntaxErrorStopsFieldValidation(t *testing.T) {
	_, faults := readConfig([]byte("listen: :8080\nother: 4\n  driver: docker\n"))
	if len(faults) != 1 || !strings.Contains(faults[0].Error(), "valid YAML") {
		t.Fatal(faults)
	}
}

func assertFaults(t *testing.T, faults []Fault, want ...string) {
	t.Helper()
	got := make([]string, 0, len(faults))
	for _, fault := range faults {
		got = append(got, fault.Error())
	}
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("want faults\n%s\ngot\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}
func refused(t *testing.T, err error, want ...string) {
	t.Helper()
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want refusal, got %v", err)
	}
	assertFaults(t, refusal.Faults, want...)
}
