package main

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

// captureRunTx gives a new run the arms of its element in the experiments its
// workflow uses, and returns the definition with their values. A trial may override
// these arms for its own run and never changes the element.
func (s *server) captureRunTx(ctx context.Context, tx *sql.Tx, run *workflow.Run, definition workflow.Spec[definitions.Job]) (workflow.Spec[definitions.Job], error) {
	launch, onTrial := ctx.Value(trialLaunchKey{}).(trialLaunch)
	if onTrial {
		if err := s.checkTrialTx(ctx, tx, launch, definition); err != nil {
			return definition, err
		}
	}
	experiments := definitions.Experiments(definition)
	if len(experiments) == 0 {
		return definition, nil
	}
	element := run.Spec.Subject()
	kept, err := s.elementRecords.ArmsTx(ctx, tx, element.Type, element.ID)
	if err != nil {
		return definition, err
	}
	maps.Copy(kept, launch.arms)
	run.Spec.Arms = definitions.DrawArms(experiments, kept)
	if !onTrial {
		if err := s.elementRecords.KeepArmsTx(ctx, tx, element.Type, element.ID, run.Spec.Arms); err != nil {
			return definition, err
		}
	}
	return definitions.InArms(definition, run.Spec.Arms), nil
}

// checkTrialArms refuses arms that the experiments of a trial do not have.
func checkTrialArms(experiments map[string]definitions.Experiment, arms map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(arms)) {
		experiment, used := experiments[name]
		if !used {
			return trialFault("arms", "an experiment used by the trial", quote(name))
		}
		if _, exists := experiment[arms[name]]; !exists {
			return trialFault("arms."+name, "an arm of the experiment", quote(arms[name]))
		}
	}
	return nil
}
