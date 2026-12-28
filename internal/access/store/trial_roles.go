package store

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"

	"code.kilantis.com/ordos/internal/access"
)

// TrialGrantsTx reads the roles bound to a job of a trial.
func (s *Store) TrialGrantsTx(ctx context.Context, tx *sql.Tx, run, job string) ([]access.Assignment, []access.Grant, error) {
	roles, err := s.assignmentsTx(ctx, tx, access.TrialPrincipal(run, job))
	if err != nil {
		return nil, nil, err
	}
	grants, err := s.resolveGrantsTx(ctx, tx, roles)
	return roles, grants, err
}

// TrialNeedsRoles reports whether the roles a draft declares for the jobs of a
// workflow differ from those the jobs hold. declared gives the roles of each
// job, with those of its workflow.
func (s *Store) TrialNeedsRoles(ctx context.Context, workflow string, declared map[string][]access.Assignment) (bool, error) {
	var differ bool
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		differ, err = s.trialNeedsRolesTx(ctx, tx, workflow, declared)
		return err
	})
	return differ, err
}

func (s *Store) trialNeedsRolesTx(ctx context.Context, tx *sql.Tx, workflow string, declared map[string][]access.Assignment) (bool, error) {
	for job, roles := range declared {
		held, err := s.jobRolesTx(ctx, tx, workflow, job)
		if err != nil {
			return false, err
		}
		if !slices.Equal(roles, held) {
			return true, nil
		}
	}
	return false, nil
}

// BindTrialRolesTx gives the jobs of a trial the roles its draft declares when
// they differ from those of the published jobs. The caller needs the right to
// assign every role on the new identities. It refuses with ErrBindingConflict
// if the choice of identity changed since the first comparison.
func (s *Store) BindTrialRolesTx(ctx context.Context, tx *sql.Tx, trial access.TrialRoles, caller access.Caller) error {
	differ, err := s.trialNeedsRolesTx(ctx, tx, trial.Workflow, trial.Jobs)
	if err != nil {
		return err
	}
	if differ != trial.Own {
		return access.ErrBindingConflict
	}
	if !differ {
		return nil
	}
	var add []access.Binding
	for _, job := range slices.Sorted(maps.Keys(trial.Jobs)) {
		if added := trial.Jobs[job]; len(added) > 0 {
			if err := s.allowRoleChangeTx(ctx, tx, access.RoleChange{Add: added}, caller); err != nil {
				return fmt.Errorf("giving the job %s of the trial its roles: %w", job, err)
			}
		}
		add = append(add, access.Binding{Principal: access.TrialPrincipal(trial.Run, job), Roles: trial.Jobs[job]})
	}
	return s.changeBindingsTx(ctx, tx, add, nil, caller.ID)
}

// UnbindTrialTx removes the roles bound to the jobs of a trial.
func (s *Store) UnbindTrialTx(ctx context.Context, tx *sql.Tx, run string) error {
	first := access.TrialPrincipal(run, "")
	// ';' follows ':', which ends the run.
	_, err := tx.ExecContext(ctx, "DELETE FROM "+s.bindings+" WHERE principal>=? AND principal<?", first, strings.TrimSuffix(first, ":")+";")
	return err
}
