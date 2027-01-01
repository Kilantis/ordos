package settings

import (
	"encoding/base64"

	"gopkg.in/yaml.v3"
)

type secrets struct {
	initialPassword string
	masterKey       []byte
	accessKey       string
	secretKey       string
	// databaseOptions complete the options of the configured database engine.
	databaseOptions map[string]string
}

// Errors identify credential fields without including their values.
func readSecrets(text []byte) (secrets, []Fault) {
	r := &configReader{file: secretsFile}
	var credentials secrets
	node, ok := r.readDocument(text, "secrets", "installation credentials")
	if !ok {
		return secrets{}, r.faults
	}
	fields := r.readFields(node, "", "a mapping of installation credentials", "master-key", "database", "store", "initial-password")
	credentials.initialPassword = r.readValue(fields["initial-password"], "initial-password", false)
	credentials.masterKey = r.readMasterKey(fields["master-key"])
	if database := fields["database"]; !blank(database) {
		if _, section := r.readOneName(database, "database", Squo); section != nil {
			credentials.databaseOptions = r.readOptions(section, "database.squo")
		}
	}
	if store := fields["store"]; !blank(store) {
		if _, section := r.readOneName(store, "store", S3); section != nil {
			bucket := r.readFields(section, "store.s3", "a mapping of S3 credentials", "access-key", "secret-key")
			credentials.accessKey = r.readValue(bucket["access-key"], "store.s3.access-key", false)
			credentials.secretKey = r.readValue(bucket["secret-key"], "store.s3.secret-key", false)
		}
	}
	return credentials, r.faults
}

func (r *configReader) readMasterKey(node *yaml.Node) []byte {
	before := len(r.faults)
	value := r.readValue(node, "master-key", true)
	if len(r.faults) != before {
		return nil
	}
	key := []byte(value)
	if node.Tag != binaryTag {
		var err error
		key, err = base64.StdEncoding.DecodeString(value)
		if err != nil {
			r.refuse("master-key", "32 bytes encoded as base64", "invalid encoding")
			return nil
		}
	}
	if len(key) != 32 {
		r.refuse("master-key", "32 bytes encoded as base64", "incorrect length")
		return nil
	}
	return key
}

// readValue also accepts YAML !!binary for storage credentials.
func (r *configReader) readValue(node *yaml.Node, where string, required bool) string {
	var value string
	switch {
	case blank(node):
	case node.Kind != yaml.ScalarNode:
		r.refuse(where, "a scalar", kindOf(node))
		return ""
	case node.Tag == binaryTag:
		if err := node.Decode(&value); err != nil {
			r.refuse(where, "a base64-encoded !!binary value", "invalid encoding")
			return ""
		}
	default:
		value = node.Value
	}
	if required && value == "" {
		r.refuse(where, "a nonempty secret value", "nothing")
	}
	return value
}
