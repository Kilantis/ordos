package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

type federationRow struct {
	Attributes []access.Attribute `json:"attributes"`
	Subject    access.Subject     `json:"subject"`
}

func (s *Store) ListFederations(ctx context.Context, name, after string, limit int) ([]access.Federation, error) {
	if limit < 1 || limit > 200 {
		return nil, fmt.Errorf("limit must be between 1 and 200")
	}
	out := []access.Federation{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,name,issuer,discovery_url,audiences,ca_bundle,attribute_mapping,enabled,created,updated FROM "+s.federations+" WHERE (instr(lower(id),lower(?))>0 OR instr(lower(coalesce(name,'')),lower(?))>0) AND id>? ORDER BY id LIMIT ?", name, name, after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			federation, err := scanFederation(rows)
			if err != nil {
				return err
			}
			out = append(out, federation)
		}
		return rows.Err()
	})
	return out, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanFederation(row rowScanner) (access.Federation, error) {
	var f access.Federation
	var name, discoveryURL, caBundle sql.NullString
	var audiences, mapping string
	var enabled int
	var created, updated int64
	if err := row.Scan(&f.ID, &name, &f.Issuer, &discoveryURL, &audiences, &caBundle, &mapping, &enabled, &created, &updated); err != nil {
		return access.Federation{}, err
	}
	f.Name = name.String
	f.DiscoveryURL = discoveryURL.String
	f.CABundle = caBundle.String
	f.Enabled = enabled != 0
	f.Created = time.Unix(0, created).UTC()
	f.Updated = time.Unix(0, updated).UTC()
	f.ETag = access.ChangeTag(f.Updated)
	if err := json.Unmarshal([]byte(audiences), &f.Audiences); err != nil {
		return access.Federation{}, err
	}
	var decodedMapping federationRow
	if err := json.Unmarshal([]byte(mapping), &decodedMapping); err != nil {
		return access.Federation{}, err
	}
	f.Attributes = decodedMapping.Attributes
	f.Subject = decodedMapping.Subject
	return f, nil
}

func (s *Store) GetFederation(ctx context.Context, id string) (access.Federation, error) {
	var out access.Federation
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.getFederationTx(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) getFederationTx(ctx context.Context, tx *sql.Tx, id string) (access.Federation, error) {
	row := tx.QueryRowContext(ctx, "SELECT id,name,issuer,discovery_url,audiences,ca_bundle,attribute_mapping,enabled,created,updated FROM "+s.federations+" WHERE id=?", id)
	f, err := scanFederation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return access.Federation{}, access.ErrNoFederation
	}
	return f, err
}

// PutFederation requires create permission for new IDs. A given ETag
// requires the stored version to match. Editing attributes
// refuses (access.ErrAttributeOrphaned) if it would drop an attribute name
// an existing grant still requires. The caller must hold every permission
// granted through this federation, checked in the mutation transaction.
func (s *Store) PutFederation(ctx context.Context, f access.Federation, caller access.Caller) error {
	return s.saveFederation(ctx, f, false, caller)
}

func (s *Store) CreateFederation(ctx context.Context, f access.Federation) error {
	return s.saveFederation(ctx, f, true, access.Caller{})
}

func (s *Store) saveFederation(ctx context.Context, f access.Federation, create bool, caller access.Caller) error {
	if err := access.CheckFederationID(f.ID); err != nil {
		return err
	}
	if err := access.CheckIssuer(f.Issuer); err != nil {
		return err
	}
	if err := access.CheckDiscoveryURL(f.DiscoveryURL); err != nil {
		return err
	}
	if err := access.CheckFederationCA(f.CABundle); err != nil {
		return err
	}
	if err := access.CheckAudiences(f.Audiences); err != nil {
		return err
	}
	if err := access.CheckAttributes(f.Attributes, f.Subject); err != nil {
		return err
	}
	audiences, err := json.Marshal(f.Audiences)
	if err != nil {
		return err
	}
	mapping, err := json.Marshal(federationRow{Attributes: f.Attributes, Subject: f.Subject})
	if err != nil {
		return err
	}

	enabled := 0
	if f.Enabled {
		enabled = 1
	}
	err = s.database.Write(ctx, func(tx *sql.Tx) error {
		existing, err := s.getFederationTx(ctx, tx, f.ID)
		if err != nil && !errors.Is(err, access.ErrNoFederation) {
			return err
		}
		now := time.Now().UnixNano()
		if !create && f.ETag != "" {
			if err != nil {
				return err
			}
			if existing.ETag != f.ETag {
				return access.ErrFederationChanged
			}
		}
		if err != nil && !create {
			if err := caller.Allow(access.FederationsCreate, access.Condition{}); err != nil {
				return err
			}
		}
		if err == nil {
			if now <= existing.Updated.UnixNano() {
				now = existing.Updated.UnixNano() + 1
			}
			if create {
				return access.ErrFederationExists
			}
			if err := s.checkFederationCeilingTx(ctx, tx, f.ID, caller); err != nil {
				return err
			}
			declared := make(map[string]struct{}, len(f.Attributes))
			for _, a := range f.Attributes {
				declared[a.Name] = struct{}{}
			}
			dropped := map[string]struct{}{}
			for _, a := range existing.Attributes {
				if _, still := declared[a.Name]; !still {
					dropped[a.Name] = struct{}{}
				}
			}
			if len(dropped) > 0 {
				orphaned, err := s.principalsRequiring(ctx, tx, f.ID, dropped)
				if err != nil {
					return err
				}
				if len(orphaned) > 0 {
					return fmt.Errorf("%w: %s", access.ErrAttributeOrphaned, strings.Join(orphaned, ", "))
				}
			}
		}
		var otherIssuer string
		err = tx.QueryRowContext(ctx, "SELECT id FROM "+s.federations+" WHERE issuer=? AND id<>?", f.Issuer, f.ID).Scan(&otherIssuer)
		if err == nil {
			return fmt.Errorf("%w: issuer %q is already used by federation %q", access.ErrInvalidFederation, f.Issuer, otherIssuer)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO "+s.federations+"(id,name,issuer,discovery_url,audiences,ca_bundle,attribute_mapping,enabled,created,updated) VALUES(?,?,?,?,?,?,?,?,?,?) "+
			"ON CONFLICT(id) DO UPDATE SET name=excluded.name,issuer=excluded.issuer,discovery_url=excluded.discovery_url,audiences=excluded.audiences,ca_bundle=excluded.ca_bundle,attribute_mapping=excluded.attribute_mapping,enabled=excluded.enabled,updated=excluded.updated",
			f.ID, nullable(f.Name), f.Issuer, nullable(f.DiscoveryURL), string(audiences), nullable(f.CABundle), string(mapping), enabled, now, now)
		return err
	})
	if err != nil {
		return err
	}
	s.invalidateFederationCache(f.ID)
	return nil
}

// Changing trust can grant access through any existing binding. Read both
// assignments and custom-role permissions in the transaction that saves trust,
// so another writer cannot add privileges between this check and the update.
func (s *Store) checkFederationCeilingTx(ctx context.Context, tx *sql.Tx, id string, caller access.Caller) error {
	bindings, err := s.federationBindingsTx(ctx, tx, id)
	if err != nil {
		return err
	}
	for _, binding := range bindings {
		grants, err := s.resolveGrantsTx(ctx, tx, binding.Roles)
		if err != nil {
			return err
		}
		for _, grant := range grants {
			if err := access.CheckCeiling(caller, grant.Permissions, grant.Condition); err != nil {
				return err
			}
		}
	}
	return nil
}

// federationPrefix begins every principal of the federation.
func federationPrefix(id string) string {
	return access.FederationPrincipalPrefix + id + ":"
}

// federationBindingsTx reads the bindings of the federation's principals.
func (s *Store) federationBindingsTx(ctx context.Context, tx *sql.Tx, id string) ([]access.Binding, error) {
	prefix := federationPrefix(id)
	return s.bindingsTx(ctx, tx, "substr(principal,1,length(?))=?", prefix, prefix)
}

// principalsRequiring lists the principals that require one of the attributes.
func (s *Store) principalsRequiring(ctx context.Context, tx *sql.Tx, federationID string, attributes map[string]struct{}) ([]string, error) {
	bindings, err := s.federationBindingsTx(ctx, tx, federationID)
	if err != nil {
		return nil, err
	}
	var principals []string
	for _, binding := range bindings {
		_, attribute, _, err := access.ParseFederationPrincipal(binding.Principal)
		if err != nil {
			return nil, err
		}
		if _, required := attributes[attribute]; required {
			principals = append(principals, binding.Principal)
		}
	}
	return principals, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) DeleteFederation(ctx context.Context, id string) error {
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM "+s.federations+" WHERE id=?", id)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return access.ErrNoFederation
		}
		prefix := federationPrefix(id)
		_, err = tx.ExecContext(ctx, "DELETE FROM "+s.bindings+" WHERE substr(principal,1,length(?))=?", prefix, prefix)
		return err
	})
	if err != nil {
		return err
	}
	s.invalidateFederationCache(id)
	return nil
}

// checkGrantAttribute rejects an attribute the federation does not declare.
// "subject" is always valid: every federation renders one identity.
func checkGrantAttribute(f access.Federation, attribute string) error {
	if attribute == access.SubjectAttribute {
		return nil
	}
	for _, a := range f.Attributes {
		if a.Name == attribute {
			return nil
		}
	}
	return fmt.Errorf("%w: %q", access.ErrUnknownAttribute, attribute)
}
