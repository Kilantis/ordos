package store

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Roles of a user.
const (
	RoleEmployee   = "employee"
	RoleFacilities = "facilities"
)

// SessionLifetime is how long a session lasts after sign-in.
const SessionLifetime = 12 * time.Hour

// User is a person who signs in: an employee, or facilities who also manage
// the rooms.
type User struct {
	Login string `json:"login"`
	Name  string `json:"name"`
	Role  string `json:"role"`
}

// ErrBadCredentials reports an unknown login or a wrong password.
var ErrBadCredentials = errors.New("bad credentials")

const pbkdf2Iterations = 600_000

// HashPassword returns "pbkdf2-sha256$<iterations>$<salt>$<key>", salt and
// key in unpadded base64.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, 32)
	if err != nil {
		return "", err
	}
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// CheckPassword reports whether password matches a HashPassword result.
func CheckPassword(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	b64 := base64.RawStdEncoding
	salt, err1 := b64.DecodeString(parts[2])
	want, err2 := b64.DecodeString(parts[3])
	if err != nil || err1 != nil || err2 != nil || iter < 1 || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash is checked for an unknown login, so it takes as long as a known one.
var dummyHash, _ = HashPassword("rooms")

// SignIn checks a login and password and opens a session; it returns the
// session token to give back in a cookie.
func (s *Store) SignIn(ctx context.Context, login, password string, now time.Time) (User, string, error) {
	var u User
	var hash string
	err := s.db.QueryRow(ctx, `SELECT login, name, role, password_hash FROM users WHERE login = $1`, login).
		Scan(&u.Login, &u.Name, &u.Role, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		CheckPassword(dummyHash, password)
		return User{}, "", ErrBadCredentials
	}
	if err != nil {
		return User{}, "", err
	}
	if !CheckPassword(hash, password) {
		return User{}, "", ErrBadCredentials
	}
	raw := make([]byte, 32)
	rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	if _, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= $1`, now); err != nil {
		return User{}, "", err
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO sessions (token_hash, login, expires_at) VALUES ($1, $2, $3)`,
		tokenHash(token), u.Login, now.Add(SessionLifetime)); err != nil {
		return User{}, "", err
	}
	return u, token, nil
}

// Session returns the user of an unexpired session, or ErrNotFound.
func (s *Store) Session(ctx context.Context, token string, now time.Time) (User, error) {
	var u User
	err := s.db.QueryRow(ctx, `SELECT u.login, u.name, u.role FROM sessions s JOIN users u ON u.login = s.login
		WHERE s.token_hash = $1 AND s.expires_at > $2`, tokenHash(token), now).Scan(&u.Login, &u.Name, &u.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// SignOut ends a session.
func (s *Store) SignOut(ctx context.Context, token string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash(token))
	return err
}

// tokenHash is how a session token is stored: a leaked table opens no session.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
