import { parseDocument, stringify } from "yaml";
import type { Definitions } from "../api/api";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

// A variable is a text, or one text per arm of an experiment.
export type Variables = NonNullable<Definitions["variables"]>;
export type Variable = Variables[string];
// Experiments by name, each with the weight of its arms.
export type Experiments = NonNullable<Definitions["experiments"]>;

// The variables of definitions, common to all their workflows, with the
// experiments that give some of them a value per arm.
export interface VariableSet {
  variables: Variables;
  experiments: Experiments;
}

export function variableSetOf(
  definitions: Definitions | undefined,
): VariableSet {
  return {
    variables: definitions?.variables ?? {},
    experiments: definitions?.experiments ?? {},
  };
}

// The definitions with this set, without the fields that are empty.
export function withVariableSet(
  definitions: Definitions,
  { variables, experiments }: VariableSet,
): Definitions {
  const { variables: _, experiments: __, ...rest } = definitions;
  return {
    ...rest,
    ...(Object.keys(experiments).length ? { experiments } : {}),
    ...(Object.keys(variables).length ? { variables } : {}),
  };
}

// The values a run can read, with the arm that gives each.
export function variableValues(
  variable: Variable,
): { arm?: string; value: string }[] {
  return typeof variable === "string"
    ? [{ value: variable }]
    : Object.entries(variable.arms)
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([arm, value]) => ({ arm, value }));
}

// The YAML form of a set, as in a project folder.
export function variablesYAML({ variables, experiments }: VariableSet): string {
  return stringify({
    type: "variables",
    ...(Object.keys(experiments).length ? { experiments } : {}),
    variables,
  });
}

export function readVariablesYAML(source: string): VariableSet {
  const document = parseDocument(source, { uniqueKeys: true, stringKeys: true });
  if (document.errors.length) throw document.errors[0];
  return readVariables(document.toJS({ maxAliasCount: 50 }));
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isVariable(value: unknown): value is Variable {
  return (
    typeof value === "string" ||
    (isRecord(value) &&
      Object.keys(value).every((key) => ["experiment", "arms"].includes(key)) &&
      typeof value.experiment === "string" &&
      isRecord(value.arms) &&
      Object.values(value.arms).every((one) => typeof one === "string"))
  );
}

// The set a document of type variables holds; throws on the first problem.
export function readVariables(value: unknown): VariableSet {
  const text = messages[currentLanguage()];
  if (!isRecord(value) || value.type !== "variables")
    throw new Error("type: variables");
  for (const key of Object.keys(value))
    if (!["type", "variables", "experiments"].includes(key))
      throw new Error(text.unknownField(key));
  if (!("variables" in value || "experiments" in value))
    throw new Error(text.missing);
  const variables = "variables" in value ? value.variables : {};
  if (!isRecord(variables)) throw new Error(text.variables);
  for (const [name, one] of Object.entries(variables))
    if (!isVariable(one)) throw new Error(text.variable(name));
  const experiments = "experiments" in value ? value.experiments : {};
  if (!isRecord(experiments)) throw new Error(text.experiments);
  for (const [name, arms] of Object.entries(experiments))
    if (
      !isRecord(arms) ||
      !Object.values(arms).every((weight) => Number.isSafeInteger(weight))
    )
      throw new Error(text.experiment(name));
  return {
    variables: variables as Variables,
    experiments: experiments as Experiments,
  };
}

// The form of a set being edited. Rows name the experiment and its arms by
// their key, which a new name does not change.
export interface VariableRow {
  name: string;
  value: string;
  experiment?: string;
  // Values by arm, for a variable of an experiment.
  arms: Record<string, string>;
}

export interface ArmRow {
  key: string;
  name: string;
  weight: string;
}

export interface ExperimentRow {
  key: string;
  name: string;
  arms: ArmRow[];
}

export interface VariableForm {
  rows: VariableRow[];
  experiments: ExperimentRow[];
}

export function formOf({ variables, experiments }: VariableSet): VariableForm {
  const byName = ([a]: [string, unknown], [b]: [string, unknown]) =>
    a.localeCompare(b);
  return {
    rows: Object.entries(variables)
      .sort(byName)
      .map(([name, variable]) =>
        typeof variable === "string"
          ? { name, value: variable, arms: {} }
          : {
              name,
              value: "",
              experiment: variable.experiment,
              arms: Object.fromEntries(
                Object.entries(variable.arms).sort(byName),
              ),
            },
      ),
    experiments: Object.entries(experiments)
      .sort(byName)
      .map(([name, arms]) => ({
        key: name,
        name,
        arms: Object.entries(arms)
          .sort(byName)
          .map(([arm, weight]) => ({
            key: arm,
            name: arm,
            weight: String(weight),
          })),
      })),
  };
}

// The set a form holds. A form with problems gives an approximation of it.
export function setOf({ rows, experiments }: VariableForm): VariableSet {
  return {
    variables: Object.fromEntries(
      rows.map((row) => {
        if (row.experiment === undefined) return [row.name, row.value];
        const experiment = experiments.find(
          (one) => one.key === row.experiment,
        );
        return [
          row.name,
          {
            experiment: experiment?.name ?? row.experiment,
            arms: Object.fromEntries(
              Object.entries(row.arms).map(([key, value]) => [
                experiment?.arms.find((arm) => arm.key === key)?.name ?? key,
                value,
              ]),
            ),
          },
        ];
      }),
    ),
    experiments: Object.fromEntries(
      experiments.map((one) => [
        one.name,
        Object.fromEntries(
          one.arms.map((arm) => [arm.name, armWeight(arm.weight) ?? 0]),
        ),
      ]),
    ),
  };
}

export function sameSet(a: VariableSet, b: VariableSet): boolean {
  return JSON.stringify(formOf(a)) === JSON.stringify(formOf(b));
}

const maxWeight = 1_000_000;

// The weight a text writes, undefined when the server would refuse it.
export function armWeight(text: string): number | undefined {
  if (!/^\d{1,7}$/.test(text.trim())) return undefined;
  const weight = Number(text);
  return weight <= maxWeight ? weight : undefined;
}

const slug = /^[a-z0-9]+(-[a-z0-9]+)*$/;

// Why the server would refuse each part of a form.
export interface FormProblems {
  rows: { name?: string; experiment?: string; arms: Record<string, string> }[];
  experiments: {
    name?: string;
    arms: { name?: string; weight?: string }[];
    weights?: string;
  }[];
  any: boolean;
}

export function formProblems({
  rows,
  experiments,
}: VariableForm): FormProblems {
  const text = messages[currentLanguage()];
  const twice = (names: string[], name: string) =>
    names.filter((one) => one === name).length > 1;
  const slugProblem = (name: string, names: string[]) =>
    name === ""
      ? text.nameRequired
      : !slug.test(name)
        ? text.nameSlug
        : twice(names, name)
          ? text.nameTwice(name)
          : undefined;
  // A variable's name is 1 to 200 bytes without surrounding whitespace.
  const nameProblem = (name: string) =>
    name === ""
      ? text.nameRequired
      : name.trim() !== name
        ? text.nameSpaces
        : new TextEncoder().encode(name).length > 200
          ? text.nameTooLong
          : twice(
                rows.map((row) => row.name),
                name,
              )
            ? text.nameTwice(name)
            : undefined;
  const rowProblems = rows.map((row) => {
    const arms: Record<string, string> = Object.create(null);
    if (row.experiment === undefined)
      return { name: nameProblem(row.name), arms };
    const experiment = experiments.find((one) => one.key === row.experiment);
    if (!experiment)
      return {
        name: nameProblem(row.name),
        experiment: text.noExperiment(row.experiment),
        arms,
      };
    for (const arm of experiment.arms)
      if (!Object.hasOwn(row.arms, arm.key)) arms[arm.key] = text.noValue;
    for (const key of Object.keys(row.arms))
      if (!experiment.arms.some((arm) => arm.key === key))
        arms[key] = text.noArm(experiment.name);
    return { name: nameProblem(row.name), arms };
  });
  const experimentProblems = experiments.map((one) => {
    const names = one.arms.map((arm) => arm.name);
    const weights = one.arms.map((arm) => armWeight(arm.weight));
    return {
      name: slugProblem(
        one.name,
        experiments.map((other) => other.name),
      ),
      arms: one.arms.map((arm, at) => ({
        name: slugProblem(arm.name, names),
        weight: weights[at] === undefined ? text.weight : undefined,
      })),
      weights: weights.every((weight) => weight === 0)
        ? text.weights
        : undefined,
    };
  });
  return {
    rows: rowProblems,
    experiments: experimentProblems,
    any:
      rowProblems.some(
        (row) => row.name || row.experiment || Object.keys(row.arms).length,
      ) ||
      experimentProblems.some(
        (one) =>
          one.name ||
          one.weights ||
          one.arms.some((arm) => arm.name || arm.weight),
      ),
  };
}

const messages = defineMessages({
  en: {
    missing: "Declare variables or experiments.",
    unknownField: (key: string) => `Unknown field ${key}.`,
    variables: "variables must map names to values.",
    variable: (name: string) =>
      `the variable ${name} must be text or {experiment: name, arms: {arm: text}}.`,
    experiments: "experiments must map names to the weights of their arms.",
    experiment: (name: string) =>
      `the experiment ${name} must map its arms to weights.`,
    nameRequired: "Enter a name.",
    nameSpaces: "No space at the start or end.",
    nameTooLong: "At most 200 bytes.",
    nameSlug: "Lowercase letters, digits and single hyphens.",
    nameTwice: (name: string) => `${name} is used twice.`,
    noExperiment: (name: string) => `There is no experiment ${name}.`,
    noArm: (name: string) => `Not an arm of ${name}.`,
    noValue: "No value yet.",
    weight: "A whole number from 0 to 1,000,000.",
    weights: "Give an arm a weight above 0.",
  },
  fr: {
    missing: "Déclarez des variables ou des expériences.",
    unknownField: (key) => `Champ inconnu ${key}.`,
    variables: "variables doit associer des noms à des valeurs.",
    variable: (name) =>
      `la variable ${name} doit être du texte ou {experiment: nom, arms: {bras: texte}}.`,
    experiments: "experiments doit associer des noms aux poids de leurs bras.",
    experiment: (name) =>
      `l'expérience ${name} doit associer ses bras à des poids.`,
    nameRequired: "Saisissez un nom.",
    nameSpaces: "Pas d'espace au début ni à la fin.",
    nameTooLong: "200 octets au plus.",
    nameSlug: "Minuscules, chiffres et tirets simples.",
    nameTwice: (name) => `${name} est utilisé deux fois.`,
    noExperiment: (name) => `L'expérience ${name} n'existe pas.`,
    noArm: (name) => `Pas un bras de ${name}.`,
    noValue: "Pas encore de valeur.",
    weight: "Un nombre entier de 0 à 1 000 000.",
    weights: "Donnez un poids supérieur à 0 à un bras.",
  },
});
