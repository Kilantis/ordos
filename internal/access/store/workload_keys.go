package store

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"github.com/go-jose/go-jose/v4"
)

// Outgoing identity tokens use their own RSA keys.
const workloadKeyBits = 2048

// EnsureWorkloadKey creates the initial key when none exists.
func (v *Vault) EnsureWorkloadKey(ctx context.Context) error {
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, "SELECT id FROM "+v.prefix+"auth_workload_keys WHERE retired_at IS NULL").Scan(&id)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = v.rotateWorkloadKey(ctx, tx, "installation")
		return err
	})
}

func (v *Vault) rotateWorkloadKey(ctx context.Context, tx *sql.Tx, actor string) (access.SigningKeyMetadata, error) {
	private, err := rsa.GenerateKey(rand.Reader, workloadKeyBits)
	if err != nil {
		return access.SigningKeyMetadata{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return access.SigningKeyMetadata{}, err
	}
	publicDER, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		return access.SigningKeyMetadata{}, err
	}
	idBytes := make([]byte, 16)
	rand.Read(idBytes)
	id := hex.EncodeToString(idBytes)
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, "UPDATE "+v.prefix+"auth_workload_keys SET retired_at=? WHERE retired_at IS NULL", now.UnixNano()); err != nil {
		return access.SigningKeyMetadata{}, err
	}
	sealed := v.seal("workload", id, der)
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+v.prefix+"auth_workload_keys(id,ciphertext,public_key,created_at) VALUES(?,?,?,?)", id, sealed, publicDER, now.UnixNano()); err != nil {
		return access.SigningKeyMetadata{}, err
	}
	item := access.SigningKeyMetadata{ID: id, Active: true, CreatedAt: now}
	return item, v.audit(ctx, tx, actor, "workload-key.rotate", id)
}

// RotateWorkloadKey retains the previous public key for unexpired tokens.
func (v *Vault) RotateWorkloadKey(ctx context.Context, actor string) (access.SigningKeyMetadata, error) {
	var item access.SigningKeyMetadata
	err := v.database.Write(ctx, func(tx *sql.Tx) error {
		var err error
		item, err = v.rotateWorkloadKey(ctx, tx, actor)
		return err
	})
	return item, err
}

func (v *Vault) ListWorkloadKeys(ctx context.Context, after string, limit int) ([]access.SigningKeyMetadata, error) {
	if limit < 1 || limit > 200 {
		return nil, access.ErrInvalidSecret
	}
	out := []access.SigningKeyMetadata{}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,created_at,retired_at FROM "+v.prefix+"auth_workload_keys WHERE id>? ORDER BY id LIMIT ?", after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item access.SigningKeyMetadata
			var at int64
			var retired sql.NullInt64
			if err := rows.Scan(&item.ID, &at, &retired); err != nil {
				return err
			}
			item.CreatedAt = time.Unix(0, at).UTC()
			item.Active = !retired.Valid
			if retired.Valid {
				at := time.Unix(0, retired.Int64).UTC()
				item.RetiredAt = &at
			}
			out = append(out, item)
		}
		return rows.Err()
	})
	return out, err
}

func (v *Vault) DeleteWorkloadKey(ctx context.Context, id, actor string, force bool) error {
	return v.database.Write(ctx, func(tx *sql.Tx) error {
		var retired sql.NullInt64
		err := tx.QueryRowContext(ctx, "SELECT retired_at FROM "+v.prefix+"auth_workload_keys WHERE id=?", id).Scan(&retired)
		if errors.Is(err, sql.ErrNoRows) {
			return access.ErrNoSigningKey
		}
		if err != nil {
			return err
		}
		if !retired.Valid || !force && time.Now().Before(time.Unix(0, retired.Int64).Add(access.WorkloadTokenLifetime)) {
			return access.ErrSigningKeyInUse
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+v.prefix+"auth_workload_keys WHERE id=?", id); err != nil {
			return err
		}
		operation := "workload-key.delete"
		if force {
			operation = "workload-key.force-delete"
		}
		return v.audit(ctx, tx, actor, operation, id)
	})
}

// workloadClaims includes the immutable workflow and execution identity.
type workloadClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Audience  string `json:"aud"`
	ExpiresAt int64  `json:"exp"`
	IssuedAt  int64  `json:"iat"`
	ID        string `json:"jti"`

	Run       string `json:"run"`
	Workflow  string `json:"workflow"`
	Element   string `json:"element"`
	Step      string `json:"step"`
	Job       string `json:"job"`
	Execution string `json:"execution"`
}

// IssueIdentityToken signs the authenticated job identity for the requested audience.
func (v *Vault) IssueIdentityToken(ctx context.Context, issuer string, job access.Job, audience string, now time.Time) (string, time.Time, error) {
	if job.Execution == "" {
		return "", time.Time{}, fmt.Errorf("field execution: identifier is required")
	}
	if audience == "" {
		return "", time.Time{}, fmt.Errorf("field audience: value is required")
	}
	if issuer == "" {
		return "", time.Time{}, fmt.Errorf("workload identity issuer is not configured")
	}
	id, private, err := v.activeWorkloadKey(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	signingKey := jose.JSONWebKey{Key: private, KeyID: id, Algorithm: string(jose.RS256), Use: "sig"}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: signingKey}, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	expiresAt := now.Add(access.WorkloadTokenLifetime)
	nonce := make([]byte, 16)
	rand.Read(nonce)
	claims := workloadClaims{
		Issuer: issuer, Subject: "ordos:execution:" + job.Execution, Audience: audience,
		ExpiresAt: expiresAt.Unix(), IssuedAt: now.Unix(), ID: hex.EncodeToString(nonce),
		Run: job.Run, Workflow: job.Workflow, Element: job.Element, Step: job.Step, Job: job.Name, Execution: job.Execution,
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, err
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		return "", time.Time{}, err
	}
	compact, err := signed.CompactSerialize()
	if err != nil {
		return "", time.Time{}, err
	}
	return compact, expiresAt, nil
}

// activeWorkloadKey unseals and returns the current active key.
func (v *Vault) activeWorkloadKey(ctx context.Context) (string, *rsa.PrivateKey, error) {
	var id string
	var sealed []byte
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT id,ciphertext FROM "+v.prefix+"auth_workload_keys WHERE retired_at IS NULL").Scan(&id, &sealed)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, access.ErrNoSigningKey
	}
	if err != nil {
		return "", nil, err
	}
	plain, err := v.open("workload", id, sealed)
	if err != nil {
		return "", nil, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(plain)
	if err != nil {
		return "", nil, err
	}
	private, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return "", nil, fmt.Errorf("stored workload key is not RSA")
	}
	return id, private, nil
}

// WorkloadJWKS returns active and retained public keys.
func (v *Vault) WorkloadJWKS(ctx context.Context) (jose.JSONWebKeySet, error) {
	set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{}}
	err := v.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id,public_key FROM "+v.prefix+"auth_workload_keys")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var publicDER []byte
			if err := rows.Scan(&id, &publicDER); err != nil {
				return err
			}
			parsed, err := x509.ParsePKIXPublicKey(publicDER)
			if err != nil {
				return err
			}
			public, ok := parsed.(*rsa.PublicKey)
			if !ok {
				continue
			}
			set.Keys = append(set.Keys, jose.JSONWebKey{Key: public, KeyID: id, Use: "sig", Algorithm: "RS256"})
		}
		return rows.Err()
	})
	return set, err
}
