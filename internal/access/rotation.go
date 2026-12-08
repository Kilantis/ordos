package access

// UpdateKeys blocks token issuance and verification while update persists and
// loads the new keyring. The callback must not call this signer. A failed update
// leaves the current keyring in use.
func (s *Signer) UpdateKeys(update func() (string, map[string][]byte, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	active, keys, err := update()
	if err != nil {
		return err
	}
	next, err := NewKeyring(s.algorithm, active, keys)
	if err != nil {
		return err
	}
	s.secret, s.activeID, s.keys = next.secret, next.activeID, next.keys
	return nil
}

// ReplaceKeys installs a validated copy of the supplied keyring.
func (s *Signer) ReplaceKeys(active string, keys map[string][]byte) error {
	return s.UpdateKeys(func() (string, map[string][]byte, error) { return active, keys, nil })
}
