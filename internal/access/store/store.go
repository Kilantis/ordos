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
	federationCache                                  sync.Map
	logins                                           loginLimit
	database                                         *db.Database
	identities, keys, sessions, assertions           string
	customRoles, bindings, federations, workloadKeys string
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

		customRoles:  prefix + "auth_custom_roles",
		bindings:     prefix + "auth_bindings",
		federations:  prefix + "auth_federations",
		workloadKeys: prefix + "auth_workload_keys",
	}, nil
}

type Session = access.Session
type Login = access.Login

// CreateIdentity adds an account without roles; bindings give it some.
func (s *Store) CreateIdentity(ctx context.Context, identity access.Identity, password string) error {
	if err := access.CheckIdentityID(identity.ID); err != nil {
		return err
	}
	var hash []byte
	switch {
	case identity.Kind != "user" && identity.Kind != "service":
		return fmt.Errorf("%w: kind must be user or service", access.ErrInvalidIdentity)
	case identity.Kind == "service" && password != "":
		return fmt.Errorf("%w: service accounts use public keys", access.ErrInvalidIdentity)
	case identity.Kind == "user":
		var err error
		if hash, err = hashPassword(password); err != nil {
			return err
		}
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		return s.createIdentityTx(ctx, tx, identity, hash)
	})
}

func (s *Store) createIdentityTx(ctx context.Context, tx *sql.Tx, identity access.Identity, hash []byte) error {
	publicID := ""
	if identity.Kind == "service" {
		var random [16]byte
		rand.Read(random[:])
		publicID = hex.EncodeToString(random[:])
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO "+s.identities+"(id,kind,password,name,enabled,public_id) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING", identity.ID, identity.Kind, hash, identity.Name, identity.Enabled, publicID)
	if err != nil {
		return err
	}
	added, err := result.RowsAffected()
	if err == nil && added == 0 {
		return access.ErrIdentityExists
	}
	return err
}

// checkPassword refuses lengths bcrypt would truncate.
func checkPassword(password string) error {
	if len(password) < 12 || len(password) > 72 {
		return fmt.Errorf("%w: password must contain 12 to 72 bytes", access.ErrInvalidIdentity)
	}
	return nil
}

func hashPassword(password string) ([]byte, error) {
	if err := checkPassword(password); err != nil {
		return nil, err
	}
	return bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
}

func (s *Store) ListIdentities(ctx context.Context, kind, name, after string, limit int) ([]access.Identity, error) {
	if limit < 1 || limit > 200 {
		return nil, fmt.Errorf("limit must be between 1 and 200")
	}
	result := []access.Identity{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,kind,name,enabled,public_id FROM "+s.identities+" WHERE kind=? AND (instr(lower(id),lower(?))>0 OR instr(lower(name),lower(?))>0) AND id>? ORDER BY id LIMIT ?", kind, name, name, after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item access.Identity
			if err := rows.Scan(&item.ID, &item.Kind, &item.Name, &item.Enabled, &item.PublicID); err != nil {
				return err
			}
			result = append(result, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range result {
			if result[i].Roles, err = s.assignmentsTx(ctx, tx, access.AccountPrincipal(result[i].Kind, result[i].ID)); err != nil {
				return err
			}
		}
		return nil
	})
	return result, err
}

func (s *Store) DeleteIdentity(ctx context.Context, id, kind string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		return s.keepAdministrator(ctx, tx, func() error {
			result, err := tx.ExecContext(ctx, "DELETE FROM "+s.identities+" WHERE id=? AND kind=?", id, kind)
			if err := requireRow(result, err); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "DELETE FROM "+s.bindings+" WHERE principal=?", access.AccountPrincipal(kind, id))
			return err
		})
	})
}

// keepAdministrator refuses a change that leaves no enabled user able to
// restore access. Checking inside the mutation's transaction prevents
// concurrent removals from each relying on the other administrator. Service
// accounts and federated principals never count.
func (s *Store) keepAdministrator(ctx context.Context, tx *sql.Tx, change func() error) error {
	had, err := s.hasAdministratorTx(ctx, tx)
	if err != nil {
		return err
	}
	if err := change(); err != nil || !had {
		return err
	}
	has, err := s.hasAdministratorTx(ctx, tx)
	if err == nil && !has {
		return access.ErrLastAdministrator
	}
	return err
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
	return s.serviceKeys(ctx, "id", account, after, limit)
}

// ServicePublicKeys reads the account and all its keys in one snapshot.
func (s *Store) ServicePublicKeys(ctx context.Context, publicID string) ([]Key, error) {
	return s.serviceKeys(ctx, "public_id", publicID, "", -1)
}

func (s *Store) serviceKeys(ctx context.Context, column, value, after string, limit int) ([]Key, error) {
	keys := []Key{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var account string
		if value == "" {
			return access.ErrNoIdentity
		}
		err := tx.QueryRowContext(ctx, "SELECT id FROM "+s.identities+" WHERE kind='service' AND "+column+"=?", value).Scan(&account)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrNoIdentity
		}
		if err != nil {
			return err
		}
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
		var kind string
		var csrfHash []byte
		err := tx.QueryRowContext(ctx, "SELECT i.id,i.kind,s.id,s.csrf_hash FROM "+s.sessions+" s JOIN "+s.identities+" i ON i.id=s.account_id WHERE i.enabled=1 AND s.token_hash=? AND s.expires>?", digest(token), now.Unix()).Scan(&caller.ID, &kind, &caller.Session, &csrfHash)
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
		caller.Proof = access.ByServiceToken
		if session {
			if len(csrfHash) == 0 {
				return access.ErrCredentials
			}
			caller.Proof = access.BySession
		}
		return s.accountGrantsTx(ctx, tx, &caller, access.AccountPrincipal(kind, caller.ID))
	})
	return caller, err
}

func (s *Store) AuthenticateService(ctx context.Context, account, session string, now time.Time) (access.Caller, error) {
	var caller access.Caller
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT i.id,s.id FROM "+s.sessions+" s JOIN "+s.identities+" i ON i.id=s.account_id JOIN "+s.keys+" k ON k.account_id=s.account_id AND k.key_id=s.key_id WHERE s.id=? AND s.account_id=? AND s.expires>? AND i.kind='service' AND i.enabled=1 AND s.csrf_hash IS NULL", session, account, now.Unix()).Scan(&caller.ID, &caller.Session)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrCredentials
		}
		if err != nil {
			return err
		}
		caller.Proof = access.ByServiceToken
		return s.accountGrantsTx(ctx, tx, &caller, access.AccountPrincipal("service", caller.ID))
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
