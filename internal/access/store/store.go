// Package store persists identities, public service keys and revocable sessions.
package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/db"
	"golang.org/x/crypto/bcrypt"
)

//go:embed schema
var schema embed.FS

func Schema(prefix string) (string, fs.FS, error) {
	if err := checkPrefix(prefix); err != nil {
		return "", nil, err
	}
	files, err := fs.Sub(schema, "schema")
	return "auth-store:" + prefix, schemaFS{FS: files, prefix: prefix}, err
}

type Store struct {
	federationCache                                          sync.Map
	logins                                                   loginLimit
	database                                                 *db.Database
	identities, keys, sessions, assertions                   string
	customRoles, federations, federationGrants, workloadKeys string
}

func New(database *db.Database, prefix string) (*Store, error) {
	if err := checkPrefix(prefix); err != nil {
		return nil, err
	}
	return &Store{
		database:   database,
		identities: prefix + "auth_identities",
		keys:       prefix + "auth_keys",
		sessions:   prefix + "auth_sessions",
		assertions: prefix + "auth_assertions",

		customRoles:      prefix + "auth_custom_roles",
		federations:      prefix + "auth_federations",
		federationGrants: prefix + "auth_federation_grants",
		workloadKeys:     prefix + "auth_workload_keys",
	}, nil
}

type Session = access.Session
type Login = access.Login

// SaveIdentity changes roles and optionally the user password. Any change
// revokes issued sessions; service public keys remain available for rotation.
func (s *Store) SaveIdentity(ctx context.Context, identity access.Identity, password string, create bool) error {
	identity.Enabled = true
	return s.saveIdentity(ctx, identity, password, create)
}

func (s *Store) CreateIdentity(ctx context.Context, identity access.Identity, password string) error {
	return s.saveIdentity(ctx, identity, password, true)
}

func (s *Store) saveIdentity(ctx context.Context, identity access.Identity, password string, create bool) error {
	if err := access.CheckIdentityID(identity.ID); err != nil {
		return err
	}
	if identity.Kind != "user" && identity.Kind != "service" {
		return fmt.Errorf("%w: kind must be user or service", access.ErrInvalidIdentity)
	}
	// Zero roles is allowed: an account can be created, or left, with no
	// grants, and IAM bindings added afterward through the same roles column.
	var hash []byte
	var err error
	if identity.Kind == "service" && password != "" {
		return fmt.Errorf("%w: service accounts use public keys", access.ErrInvalidIdentity)
	}
	if identity.Kind == "user" && (create || password != "") {
		if len(password) < 12 || len(password) > 72 {
			return fmt.Errorf("%w: password must contain 12 to 72 bytes", access.ErrInvalidIdentity)
		}
		hash, err = bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
	}
	roles, _ := json.Marshal(identity.Roles)
	now := time.Now().UTC().UnixNano()
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.checkRolesExistTx(ctx, tx, identity.Roles); err != nil {
			return err
		}
		var kind string
		err := tx.QueryRowContext(ctx, "SELECT kind FROM "+s.identities+" WHERE id=?", identity.ID).Scan(&kind)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if create {
			if err == nil {
				return access.ErrIdentityExists
			}
			publicID := ""
			if identity.Kind == "service" {
				var random [16]byte
				rand.Read(random[:])
				publicID = hex.EncodeToString(random[:])
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO "+s.identities+"(id,kind,roles,password,updated,name,enabled,public_id) VALUES(?,?,?,?,?,?,?,?)", identity.ID, identity.Kind, string(roles), hash, now, identity.Name, identity.Enabled, publicID)
			return err
		}
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrNoIdentity
		}
		if kind != identity.Kind {
			return fmt.Errorf("%w: identity kind cannot change", access.ErrInvalidIdentity)
		}
		if identity.Kind == "user" {
			manages, err := s.canManageIdentitiesTx(ctx, tx, identity.Roles)
			if err != nil {
				return err
			}
			if !manages {
				if err := s.keepAdministrator(ctx, tx, identity.ID); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE "+s.identities+" SET roles=?, password=COALESCE(?,password), updated=? WHERE id=?", string(roles), hash, now, identity.ID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM "+s.sessions+" WHERE account_id=?", identity.ID)
		return err
	})
}

func (s *Store) ListIdentities(ctx context.Context, kind, name, after string, limit int) ([]access.Identity, error) {
	if limit < 1 || limit > 200 {
		return nil, fmt.Errorf("limit must be between 1 and 200")
	}
	result := []access.Identity{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,kind,roles,name,enabled,public_id FROM "+s.identities+" WHERE kind=? AND (instr(lower(id),lower(?))>0 OR instr(lower(name),lower(?))>0) AND id>? ORDER BY id LIMIT ?", kind, name, name, after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item access.Identity
			var roles string
			if err := rows.Scan(&item.ID, &item.Kind, &roles, &item.Name, &item.Enabled, &item.PublicID); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(roles), &item.Roles); err != nil {
				return err
			}
			result = append(result, item)
		}
		return rows.Err()
	})
	return result, err
}

func (s *Store) DeleteIdentity(ctx context.Context, id, kind string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if kind == "user" {
			if err := s.keepAdministrator(ctx, tx, id); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM "+s.identities+" WHERE id=? AND kind=?", id, kind)
		return requireRow(result, err)
	})
}

// checkRolesExistTx rejects a role name that is neither builtin nor an
// existing custom role, so an identity or binding can never reference a role
// that does not exist.
func (s *Store) checkRolesExistTx(ctx context.Context, tx *sql.Tx, roles []access.Role) error {
	for _, role := range roles {
		if role.Valid() {
			continue
		}
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+s.customRoles+" WHERE name=?", string(role)).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("%w: unknown role %q", access.ErrInvalidIdentity, role)
		}
	}
	return nil
}

// canManageIdentitiesTx checks whether a human can restore administrative access.
func (s *Store) canManageIdentitiesTx(ctx context.Context, tx *sql.Tx, roles []access.Role) (bool, error) {
	permissions, err := s.resolvePermissionsTx(ctx, tx, roles)
	if err != nil {
		return false, err
	}
	for _, permission := range permissions {
		switch permission {
		case access.IAMBindingsUpdate:
			return true, nil
		}
	}
	return false, nil
}

// Check inside the mutation transaction so concurrent removals cannot both
// rely on the other administrator remaining available. Only local kind='user'
// identities count toward "last human administrator"; service accounts and
// fed: federation grants never do, by design.
func (s *Store) keepAdministrator(ctx context.Context, tx *sql.Tx, excluded string) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,roles FROM "+s.identities+" WHERE kind='user' AND enabled=1")
	if err != nil {
		return err
	}
	defer rows.Close()
	type candidate struct {
		id    string
		roles []access.Role
	}
	var candidates []candidate
	for rows.Next() {
		var id, encoded string
		if err := rows.Scan(&id, &encoded); err != nil {
			return err
		}
		var roles []access.Role
		if err := json.Unmarshal([]byte(encoded), &roles); err != nil {
			return err
		}
		candidates = append(candidates, candidate{id, roles})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	removesAdministrator, alternative := false, false
	for _, c := range candidates {
		manages, err := s.canManageIdentitiesTx(ctx, tx, c.roles)
		if err != nil {
			return err
		}
		if !manages {
			continue
		}
		if c.id == excluded {
			removesAdministrator = true
		} else {
			alternative = true
		}
	}
	if removesAdministrator && !alternative {
		return access.ErrLastAdministrator
	}
	return nil
}

func (s *Store) PutKey(ctx context.Context, account, keyID, publicPEM string) error {
	if access.CheckIdentityID(keyID) != nil || len(keyID) > 120 {
		return fmt.Errorf("%w: key ID must contain 1 to 120 UTF-8 bytes without control characters or surrounding whitespace", access.ErrInvalidIdentity)
	}
	public, err := access.ParseServicePublicKey(publicPEM)
	if err != nil {
		return fmt.Errorf("%w: %s", access.ErrInvalidIdentity, err)
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		var kind string
		if err := tx.QueryRowContext(ctx, "SELECT kind FROM "+s.identities+" WHERE id=?", account).Scan(&kind); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return access.ErrNoIdentity
			}
			return err
		}
		if kind != "service" {
			return fmt.Errorf("%w: public keys require a service account", access.ErrInvalidIdentity)
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO "+s.keys+"(account_id,key_id,public_key) VALUES(?,?,?) ON CONFLICT(account_id,key_id) DO NOTHING", account, keyID, []byte(public))
		if err != nil {
			return err
		}
		added, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if added == 0 {
			return access.ErrKeyExists
		}
		return nil
	})
}

type Key = access.ServiceKey

func (s *Store) ListKeys(ctx context.Context, account, after string, limit int) ([]Key, error) {
	if limit < 1 || limit > 200 {
		return nil, fmt.Errorf("%w: limit must be between 1 and 200", access.ErrInvalidIdentity)
	}
	keys := []Key{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT key_id,public_key FROM "+s.keys+" WHERE account_id=? AND key_id>? ORDER BY key_id LIMIT ?", account, after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key Key
			var public []byte
			if err := rows.Scan(&key.ID, &public); err != nil {
				return err
			}
			key.PublicKey, err = access.EncodeServicePublicKey(ed25519.PublicKey(public))
			if err != nil {
				return err
			}
			keys = append(keys, key)
		}
		return rows.Err()
	})
	return keys, err
}
func (s *Store) DeleteKey(ctx context.Context, account, keyID string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM "+s.keys+" WHERE account_id=? AND key_id=?", account, keyID)
		if err := requireRow(result, err); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM "+s.sessions+" WHERE account_id=? AND key_id=?", account, keyID)
		return err
	})
}

func (s *Store) Login(ctx context.Context, id, password string, now time.Time) (Login, error) {
	if err := s.logins.acquire(now); err != nil {
		return Login{}, err
	}
	defer s.logins.release()
	var hash []byte
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT password FROM "+s.identities+" WHERE id=? AND kind='user' AND enabled=1", id).Scan(&hash)
	})
	if errors.Is(err, sql.ErrNoRows) {
		hash = dummyHash
	} else if err != nil {
		return Login{}, err
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		return Login{}, access.ErrCredentials
	}
	login := newLogin(id, true, now, 12*time.Hour)
	err = s.database.Write(ctx, func(tx *sql.Tx) error {
		var current []byte
		if err := tx.QueryRowContext(ctx, "SELECT password FROM "+s.identities+" WHERE id=? AND kind='user' AND enabled=1", id).Scan(&current); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return access.ErrCredentials
			}
			return err
		}
		if subtle.ConstantTimeCompare(hash, current) != 1 {
			return access.ErrCredentials
		}
		return s.saveLogin(ctx, tx, login, "")
	})
	return login, err
}

// A valid cost-10 hash keeps unknown-user verification on the normal password path.
var dummyHash = []byte("$2a$10$7EqJtq98hPqEX7fNZaFWoO5R7S4aDKCnZ9ROOSYXQQphGlvfFxh0i")

func (s *Store) Exchange(ctx context.Context, assertion, audience string, now time.Time) (Login, error) {
	claims, keyID, err := access.ReadServiceAssertion(assertion)
	if err != nil {
		return Login{}, err
	}
	login := newLogin(claims.Subject, false, now, 5*time.Minute)
	var public []byte
	err = s.database.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT k.public_key FROM "+s.keys+" k JOIN "+s.identities+" i ON i.id=k.account_id WHERE k.account_id=? AND k.key_id=? AND i.enabled=1", claims.Subject, keyID).Scan(&public)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Login{}, access.ErrCredentials
	}
	if err != nil {
		return Login{}, err
	}
	verified, err := access.VerifyServiceAssertion(assertion, audience, ed25519.PublicKey(public), now)
	if err != nil {
		return Login{}, err
	}
	err = s.database.Write(ctx, func(tx *sql.Tx) error {
		// Rotation or deletion between verification and admission invalidates this key.
		var current []byte
		if err := tx.QueryRowContext(ctx, "SELECT k.public_key FROM "+s.keys+" k JOIN "+s.identities+" i ON i.id=k.account_id WHERE k.account_id=? AND k.key_id=? AND i.enabled=1", claims.Subject, keyID).Scan(&current); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return access.ErrCredentials
			}
			return err
		}
		if subtle.ConstantTimeCompare(current, public) != 1 {
			return access.ErrCredentials
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.assertions+" WHERE expires<=?", now.Unix()); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO "+s.assertions+"(account_id,assertion_id,expires) VALUES(?,?,?) ON CONFLICT DO NOTHING", verified.Subject, verified.ID, verified.ExpiresAt)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return access.ErrCredentials
		}
		return s.saveLogin(ctx, tx, login, keyID)
	})
	return login, err
}

// Authenticate reads current roles, so edits and credential revocation take effect immediately.
func (s *Store) Authenticate(ctx context.Context, token, csrf string, session, mutation bool, now time.Time) (access.Caller, error) {
	var caller access.Caller
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var roles, kind string
		var csrfHash []byte
		err := tx.QueryRowContext(ctx, "SELECT i.id,i.kind,i.roles,s.id,s.csrf_hash FROM "+s.sessions+" s JOIN "+s.identities+" i ON i.id=s.account_id WHERE i.enabled=1 AND s.token_hash=? AND s.expires>?", digest(token), now.Unix()).Scan(&caller.ID, &kind, &roles, &caller.Session, &csrfHash)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrCredentials
		}
		if err != nil {
			return err
		}
		if session != (kind == "user") {
			return access.ErrCredentials
		}
		if session && mutation && (csrf == "" || subtle.ConstantTimeCompare(csrfHash, digest(csrf)) != 1) {
			return access.ErrCredentials
		}
		if err := json.Unmarshal([]byte(roles), &caller.Roles); err != nil {
			return err
		}
		caller.Proof = access.ByServiceToken
		if session {
			if len(csrfHash) == 0 {
				return access.ErrCredentials
			}
			caller.Proof = access.BySession
		}
		return nil
	})
	return caller, err
}

func (s *Store) AuthenticateService(ctx context.Context, account, session string, now time.Time) (access.Caller, error) {
	var caller access.Caller
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var roles string
		err := tx.QueryRowContext(ctx, "SELECT i.id,i.roles,s.id FROM "+s.sessions+" s JOIN "+s.identities+" i ON i.id=s.account_id JOIN "+s.keys+" k ON k.account_id=s.account_id AND k.key_id=s.key_id WHERE s.id=? AND s.account_id=? AND s.expires>? AND i.kind='service' AND i.enabled=1 AND s.csrf_hash IS NULL", session, account, now.Unix()).Scan(&caller.ID, &roles, &caller.Session)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrCredentials
		}
		if err != nil {
			return err
		}
		caller.Proof = access.ByServiceToken
		return json.Unmarshal([]byte(roles), &caller.Roles)
	})
	return caller, err
}

func (s *Store) Renew(ctx context.Context, sessionID, account string, now time.Time) (Login, error) {
	login := newLogin(account, true, now, 12*time.Hour)
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM "+s.sessions+" WHERE id=? AND account_id=? AND csrf_hash IS NOT NULL AND expires>?", sessionID, account, now.Unix())
		if err := requireRow(result, err); err != nil {
			return err
		}
		return s.saveLogin(ctx, tx, login, "")
	})
	return login, err
}
func (s *Store) RevokeSession(ctx context.Context, id, account string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		query := "DELETE FROM " + s.sessions + " WHERE id=?"
		args := []any{id}
		if account != "" {
			query += " AND account_id=?"
			args = append(args, account)
		}
		result, err := tx.ExecContext(ctx, query, args...)
		return requireRow(result, err)
	})
}
func (s *Store) ListSessions(ctx context.Context, account, after string, limit int, now time.Time) ([]Session, error) {
	if limit < 1 || limit > 200 {
		return nil, fmt.Errorf("limit must be between 1 and 200")
	}
	sessions := []Session{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,account_id,created,expires FROM "+s.sessions+" WHERE account_id=? AND id>? AND expires>? ORDER BY id LIMIT ?", account, after, now.Unix(), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item Session
			var created, expires int64
			if err := rows.Scan(&item.ID, &item.Account, &created, &expires); err != nil {
				return err
			}
			item.Created = time.Unix(created, 0).UTC()
			item.Expires = time.Unix(expires, 0).UTC()
			sessions = append(sessions, item)
		}
		return rows.Err()
	})
	return sessions, err
}

func newLogin(account string, browser bool, now time.Time, lifetime time.Duration) Login {
	login := Login{Session: Session{Account: account, Created: now.UTC(), Expires: now.Add(lifetime).UTC()}}
	for _, target := range []*string{&login.Session.ID, &login.Token} {
		value := make([]byte, 32)
		rand.Read(value)
		*target = base64.RawURLEncoding.EncodeToString(value)
	}
	if browser {
		login.CSRF = access.SessionCSRF(login.Token)
	}
	return login
}
func (s *Store) saveLogin(ctx context.Context, tx *sql.Tx, login Login, keyID string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.sessions+" WHERE expires<=?", login.Session.Created.Unix()); err != nil {
		return err
	}
	var csrf []byte
	if login.CSRF != "" {
		csrf = digest(login.CSRF)
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO "+s.sessions+"(id,account_id,key_id,token_hash,csrf_hash,created,expires) VALUES(?,?,?,?,?,?,?)", login.Session.ID, login.Session.Account, keyID, digest(login.Token), csrf, login.Session.Created.Unix(), login.Session.Expires.Unix())
	return err
}
func digest(value string) []byte { sum := sha256.Sum256([]byte(value)); return sum[:] }
func requireRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return access.ErrNoIdentity
	}
	return nil
}

// LoginOIDC opens a session for an explicitly mapped, verified external identity.
func (s *Store) LoginOIDC(ctx context.Context, id string, now time.Time) (Login, error) {
	login := newLogin(id, true, now, 12*time.Hour)
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+s.identities+" WHERE id=? AND kind='user' AND enabled=1)", id).Scan(&active); err != nil {
			return err
		}
		if !active {
			return access.ErrCredentials
		}
		return s.saveLogin(ctx, tx, login, "")
	})
	if err != nil {
		return Login{}, err
	}
	return login, nil
}
