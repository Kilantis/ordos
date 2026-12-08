package corpus

import "slices"

// Select narrows granted scopes using client filters. resolve turns a client
// scope into an identity the caller is allowed to name — on a job request only
// the server's own run and element identities.
func Select(granted Filter, scopes []Scope, keys []string, resolve func(Scope) (Scope, error)) (Filter, error) {
	if len(scopes) > 256 || len(keys) > 8192 {
		return nil, &ValidationError{Field: "filters", Problem: "too many scopes or keys"}
	}
	resolved := make([]Scope, len(scopes))
	var err error
	for i, scope := range scopes {
		if resolved[i], err = resolve(scope); err != nil {
			return nil, err
		}
	}
	selection := Filter{}
	matched := make([]bool, len(resolved))
	for _, grant := range granted {
		if len(resolved) == 0 {
			selection = append(selection, grant)
			continue
		}
		for i, scope := range resolved {
			if grant.AllScopes || grant.Scope == scope {
				selected := grant
				selected.AllScopes, selected.Scope = false, scope
				selection = append(selection, selected)
				if len(selection) > 256 {
					return nil, &ValidationError{Field: "filters", Problem: "must resolve to at most 256 scope selections"}
				}
				matched[i] = true
			}
		}
	}
	for _, match := range matched {
		if !match {
			return nil, ErrForbidden
		}
	}
	return Restrict(selection, granted, keys)
}

// Restrict intersects a requested filter with the granted one. A nil request
// means the whole grant.
func Restrict(requested, granted Filter, keys []string) (Filter, error) {
	if requested == nil {
		requested = granted
	}
	if len(requested) > 256 {
		return nil, &ValidationError{Field: "filters", Problem: "must resolve to at most 256 scope selections"}
	}
	if err := requested.Validate(); err != nil {
		return nil, err
	}
	result := make(Filter, 0, len(requested))
	for _, wanted := range requested {
		selection, err := restrictSelection(wanted, granted)
		if err != nil {
			return nil, err
		}
		result = append(result, selection)
	}
	return restrictKeys(result, keys)
}

func restrictSelection(wanted Selector, allowed Filter) (Selector, error) {
	matched := false
	granted := map[string]bool{}
	for _, grant := range allowed {
		if !grant.AllScopes && (wanted.AllScopes || grant.Scope != wanted.Scope) {
			continue
		}
		matched = true
		if grant.Keys == nil {
			return wanted, nil
		}
		for _, key := range grant.Keys {
			granted[key] = true
		}
	}
	if !matched {
		return Selector{}, ErrForbidden
	}
	if wanted.Keys == nil {
		wanted.Keys = make([]string, 0, len(granted))
		for key := range granted {
			wanted.Keys = append(wanted.Keys, key)
		}
		slices.Sort(wanted.Keys)
	} else {
		for _, key := range wanted.Keys {
			if !granted[key] {
				return Selector{}, ErrForbidden
			}
		}
	}
	return wanted, nil
}

func restrictKeys(selected Filter, keys []string) (Filter, error) {
	if keys == nil {
		return selected, nil
	}
	for _, key := range keys {
		if !ValidKey(key) {
			return nil, &ValidationError{Field: "keys", Problem: "must contain valid keys"}
		}
	}
	seen := make(map[string]bool)
	narrowed := Filter{}
	boundKeys := 0
	for _, selection := range selected {
		var retained []string
		for _, key := range keys {
			if selection.Keys == nil || slices.Contains(selection.Keys, key) {
				boundKeys++
				if boundKeys > 8192 {
					return nil, &ValidationError{Field: "filters", Problem: "must resolve to at most 8192 scope/key selections"}
				}
				retained = append(retained, key)
				seen[key] = true
			}
		}
		if len(retained) > 0 {
			selection.Keys = retained
			narrowed = append(narrowed, selection)
		}
	}
	for _, key := range keys {
		if !seen[key] {
			return nil, ErrForbidden
		}
	}
	return narrowed, nil
}
