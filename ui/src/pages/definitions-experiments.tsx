import type { ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close, Plus } from "../../../design-system/src/components/icons";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { formatPercent } from "../format";
import { armWeight } from "./definitions-variable-set";
import type {
  ArmRow,
  ExperimentRow,
  FormProblems,
  VariableForm,
} from "./definitions-variable-set";

// A form with one more experiment, of two equal arms.
export function withNewExperiment(form: VariableForm): VariableForm {
  const arm = (name: string): ArmRow => ({
    key: crypto.randomUUID(),
    name,
    weight: "50",
  });
  return {
    ...form,
    experiments: [
      ...form.experiments,
      { key: crypto.randomUUID(), name: "", arms: [arm("a"), arm("b")] },
    ],
  };
}

function nextArm({ arms }: ExperimentRow): ArmRow {
  const letters = [..."abcdefghijklmnopqrstuvwxyz"];
  return {
    key: crypto.randomUUID(),
    name:
      letters.find((letter) => !arms.some((arm) => arm.name === letter)) ?? "",
    weight: arms[arms.length - 1]?.weight ?? "50",
  };
}

// The experiments of the definitions shown: the arms of each and their weight,
// with the variables that take their value from the arm.
export function Experiments({
  form,
  problems,
  editable,
  saving,
  change,
  comparable,
}: {
  form: VariableForm;
  problems: FormProblems["experiments"];
  editable: boolean;
  saving: boolean;
  change: (form: VariableForm) => void;
  // The published experiments, whose arms the statistics compare.
  comparable: string[];
}): ReactElement | null {
  const text = useMessages(messages);
  if (form.experiments.length === 0) return null;
  const replace = (at: number, next: Partial<ExperimentRow>) =>
    change({
      ...form,
      experiments: form.experiments.map((one, index) =>
        index === at ? { ...one, ...next } : one,
      ),
    });
  function removeArm(at: number, key: string): void {
    const experiment = form.experiments[at];
    change({
      experiments: form.experiments.map((one, index) =>
        index === at
          ? { ...one, arms: one.arms.filter((arm) => arm.key !== key) }
          : one,
      ),
      rows: form.rows.map((row) => {
        if (row.experiment !== experiment.key) return row;
        const { [key]: _, ...arms } = row.arms;
        return { ...row, arms };
      }),
    });
  }
  return (
    <section className="definitions-experiments" aria-label={text.experiments}>
      <h2>{text.experiments}</h2>
      <p className="sub">{text.hint}</p>
      {form.experiments.map((experiment, at) => {
        const n = at + 1;
        const problem = problems[at];
        const weights = experiment.arms.map((arm) => armWeight(arm.weight));
        const total = weights.reduce((sum: number, one) => sum + (one ?? 0), 0);
        const used = form.rows
          .filter((row) => row.experiment === experiment.key)
          .map((row) => row.name)
          .filter(Boolean);
        const label = experiment.name || String(n);
        return (
          <article
            key={experiment.key}
            className="definitions-experiment"
            aria-label={text.experiment(label)}
          >
            <header>
              {editable ? (
                <span className="definitions-experiment__name">
                  <input
                    disabled={saving}
                    value={experiment.name}
                    aria-label={text.nameOf(n)}
                    aria-invalid={problem.name ? true : undefined}
                    placeholder={text.namePlaceholder}
                    spellCheck={false}
                    onChange={(event) =>
                      replace(at, { name: event.target.value })
                    }
                  />
                  {problem.name && (
                    <span className="ds-field__error">{problem.name}</span>
                  )}
                </span>
              ) : (
                <h3>
                  <code>{experiment.name}</code>
                </h3>
              )}
              <span className="definitions-experiment__tools">
                {comparable.includes(experiment.name) && (
                  <Link
                    className="ds-button ds-button--quiet"
                    to="/statistics"
                    search={{
                      window: "30 days",
                      workflow: "",
                      experiment: experiment.name,
                    }}
                  >
                    {text.compare}
                  </Link>
                )}
                {editable && (
                  <Button
                    variant="quiet"
                    disabled={saving || used.length > 0}
                    title={used.length > 0 ? text.inUse : undefined}
                    aria-label={text.removeOf(label)}
                    onClick={() =>
                      change({
                        ...form,
                        experiments: form.experiments.filter(
                          (one) => one.key !== experiment.key,
                        ),
                      })
                    }
                  >
                    {text.remove}
                  </Button>
                )}
              </span>
            </header>
            <p className="sub">
              {used.length > 0 ? text.usedBy(used.join(", ")) : text.unused}
            </p>
            <table>
              <thead>
                <tr>
                  <th scope="col">{text.arm}</th>
                  <th scope="col">{text.weight}</th>
                  <th scope="col">{text.share}</th>
                  {editable && (
                    <th scope="col">
                      <span className="ds-visually-hidden">{text.actions}</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {experiment.arms.map((arm, index) => {
                  const edit = (next: Partial<ArmRow>) =>
                    replace(at, {
                      arms: experiment.arms.map((one) =>
                        one.key === arm.key ? { ...one, ...next } : one,
                      ),
                    });
                  const wrong = problem.arms[index];
                  return (
                    <tr key={arm.key}>
                      <td>
                        {editable ? (
                          <input
                            disabled={saving}
                            value={arm.name}
                            aria-label={text.armOf(index + 1, label)}
                            aria-invalid={wrong.name ? true : undefined}
                            spellCheck={false}
                            onChange={(event) =>
                              edit({ name: event.target.value })
                            }
                          />
                        ) : (
                          <code>{arm.name}</code>
                        )}
                        {wrong.name && (
                          <span className="ds-field__error">{wrong.name}</span>
                        )}
                      </td>
                      <td>
                        {editable ? (
                          <input
                            disabled={saving}
                            inputMode="numeric"
                            value={arm.weight}
                            aria-label={text.weightOf(
                              arm.name || String(index + 1),
                              label,
                            )}
                            aria-invalid={wrong.weight ? true : undefined}
                            onChange={(event) =>
                              edit({ weight: event.target.value })
                            }
                          />
                        ) : (
                          arm.weight
                        )}
                        {wrong.weight && (
                          <span className="ds-field__error">
                            {wrong.weight}
                          </span>
                        )}
                      </td>
                      <td className="definitions-experiment__share">
                        {total > 0 && weights[index] !== undefined
                          ? formatPercent(weights[index] / total)
                          : "—"}
                      </td>
                      {editable && (
                        <td>
                          <IconButton
                            label={text.removeArm(
                              arm.name || String(index + 1),
                              label,
                            )}
                            disabled={saving || experiment.arms.length === 1}
                            onClick={() => removeArm(at, arm.key)}
                          >
                            <Close size={14} />
                          </IconButton>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
            {problem.weights && (
              <p className="ds-field__error">{problem.weights}</p>
            )}
            {editable && (
              <Button
                variant="quiet"
                disabled={saving}
                icon={<Plus size={14} />}
                onClick={() =>
                  replace(at, {
                    arms: [...experiment.arms, nextArm(experiment)],
                  })
                }
              >
                {text.addArm}
              </Button>
            )}
          </article>
        );
      })}
    </section>
  );
}

const messages = defineMessages({
  en: {
    experiments: "Experiments",
    hint: "The first run of an element that uses an experiment draws one of its arms by weight. The element keeps this arm, even if its weight becomes 0, and draws again if you remove it.",
    experiment: (name: string) => `Experiment ${name}`,
    nameOf: (n: number) => `Name of experiment ${n}`,
    namePlaceholder: "review-depth",
    arm: "Arm",
    weight: "Weight",
    share: "Share",
    actions: "Actions",
    armOf: (n: number, name: string) => `Name of arm ${n} of ${name}`,
    weightOf: (arm: string, name: string) => `Weight of arm ${arm} of ${name}`,
    addArm: "Add an arm",
    removeArm: (arm: string, name: string) => `Remove arm ${arm} of ${name}`,
    usedBy: (names: string) => `Gives its value to ${names}.`,
    unused: "No variable uses it.",
    remove: "Remove",
    removeOf: (name: string) => `Remove experiment ${name}`,
    inUse: "Give its variables a single value first.",
    compare: "Compare its arms",
  },
  fr: {
    experiments: "Expériences",
    hint: "Le premier run d'un élément qui utilise une expérience tire un de ses bras selon leur poids. L'élément garde ce bras, même si son poids passe à 0, et en tire un autre si vous le retirez.",
    experiment: (name) => `Expérience ${name}`,
    nameOf: (n) => `Nom de l'expérience ${n}`,
    namePlaceholder: "review-depth",
    arm: "Bras",
    weight: "Poids",
    share: "Part",
    actions: "Actions",
    armOf: (n, name) => `Nom du bras ${n} de ${name}`,
    weightOf: (arm, name) => `Poids du bras ${arm} de ${name}`,
    addArm: "Ajouter un bras",
    removeArm: (arm, name) => `Retirer le bras ${arm} de ${name}`,
    usedBy: (names) => `Donne sa valeur à ${names}.`,
    unused: "Aucune variable ne l'utilise.",
    remove: "Retirer",
    removeOf: (name) => `Retirer l'expérience ${name}`,
    inUse: "Donnez d'abord une valeur unique à ses variables.",
    compare: "Comparer ses bras",
  },
});
