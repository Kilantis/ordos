package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

// Pending requests expire after five minutes and are capped independently of
// persistent accounts. A user code never grants access without its device secret.
func (s *Store) CreateDevice(ctx context.Context, now time.Time) (access.DeviceAuthorization, error) {
	code := strings.ToUpper(rand.Text()[:8])
	device := access.DeviceAuthorization{DeviceCode: rand.Text(), UserCode: code[:4] + "-" + code[4:], ExpiresIn: 300, Interval: 5}
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		table := s.identities + "_devices"
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE expires<=?", now.Unix()); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil {
			return err
		}
		if count >= 1024 {
			return access.ErrLoginBusy
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO "+table+"(token_hash,user_code,expires) VALUES(?,?,?)", digest(device.DeviceCode), device.UserCode, now.Add(5*time.Minute).Unix())
		return err
	})
	return device, err
}
func (s *Store) ApproveDevice(ctx context.Context, code, browserSession string, now time.Time) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "UPDATE "+s.identities+"_devices SET browser_session=? WHERE user_code=? AND expires>? AND browser_session IS NULL AND EXISTS (SELECT 1 FROM "+s.sessions+" WHERE id=? AND csrf_hash IS NOT NULL AND expires>?)", browserSession, code, now.Unix(), browserSession, now.Unix())
		err = requireRow(result, err)
		if errors.Is(err, access.ErrNoIdentity) {
			return access.ErrCredentials
		}
		return err
	})
}
func (s *Store) ExchangeDevice(ctx context.Context, secret string, now time.Time) (access.Login, error) {
	var login access.Login
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		var session sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT browser_session FROM "+s.identities+"_devices WHERE token_hash=? AND expires>?", digest(secret), now.Unix()).Scan(&session); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return access.ErrCredentials
			}
			return err
		}
		if !session.Valid {
			return access.ErrAuthorizationPending
		}
		var account string
		if err := tx.QueryRowContext(ctx, "SELECT account_id FROM "+s.sessions+" WHERE id=? AND csrf_hash IS NOT NULL AND expires>?", session.String, now.Unix()).Scan(&account); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return access.ErrCredentials
			}
			return err
		}
		login = newLogin(account, false, now, 30*24*time.Hour)
		if err := s.saveLogin(ctx, tx, login, "cli"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM "+s.identities+"_devices WHERE token_hash=?", digest(secret))
		return err
	})
	return login, err
}

// Refresh credentials are confined to CLI sessions. They never authenticate
// ordinary API calls, and their absolute lifetime is not extended by renewal.
func (s *Store) RefreshCLI(ctx context.Context, token string, now time.Time) (access.Login, error) {
	var login access.Login
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var created, expires int64
		err := tx.QueryRowContext(ctx, "SELECT s.id,s.account_id,s.created,s.expires FROM "+s.sessions+" s JOIN "+s.identities+" i ON i.id=s.account_id WHERE s.token_hash=? AND s.key_id='cli' AND s.csrf_hash IS NULL AND i.kind='user' AND i.enabled=1 AND s.expires>?", digest(token), now.Unix()).Scan(&login.Session.ID, &login.Session.Account, &created, &expires)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrCredentials
		}
		login.Session.Created = time.Unix(created, 0)
		login.Session.Expires = time.Unix(expires, 0)
		return err
	})
	return login, err
}
func (s *Store) AuthenticateCLI(ctx context.Context, account, session string, now time.Time) (access.Caller, error) {
	caller := access.Caller{Proof: access.ByCLIToken}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var roles string
		err := tx.QueryRowContext(ctx, "SELECT i.id,i.roles,s.id FROM "+s.sessions+" s JOIN "+s.identities+" i ON i.id=s.account_id WHERE s.id=? AND i.id=? AND i.kind='user' AND i.enabled=1 AND s.key_id='cli' AND s.csrf_hash IS NULL AND s.expires>?", session, account, now.Unix()).Scan(&caller.ID, &roles, &caller.Session)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrCredentials
		}
		if err != nil {
			return err
		}
		return json.Unmarshal([]byte(roles), &caller.Roles)
	})
	return caller, err
}
