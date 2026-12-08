package main

import (
	"context"

	"code.kilantis.com/ordos/internal/access"
	authstore "code.kilantis.com/ordos/internal/access/store"
)

type signingKeysPort struct {
	*authstore.Vault
	signer *access.Signer
}

func (p *signingKeysPort) RotateSigningKey(ctx context.Context, actor string) (access.SigningKeyMetadata, error) {
	var out access.SigningKeyMetadata
	err := p.signer.UpdateKeys(func() (string, map[string][]byte, error) {
		var err error
		var active string
		var keys map[string][]byte
		out, active, keys, err = p.Vault.RotateSigningKeyring(ctx, actor)
		return active, keys, err
	})
	return out, err
}

func (p *signingKeysPort) DeleteSigningKey(ctx context.Context, id, actor string, force bool) error {
	return p.signer.UpdateKeys(func() (string, map[string][]byte, error) {
		return p.Vault.DeleteSigningKeyring(ctx, id, actor, force)
	})
}
