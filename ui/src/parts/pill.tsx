import { Status } from "../../../design-system/src/components/Status";
import type { StatusTone } from "../../../design-system/src/components/Status";
import type { ReactElement } from "react";
import {
  currentLanguage,
  defineMessages,
  useLanguage,
} from "../../../design-system/src/i18n";
import type { AttemptState, State } from "../api/api";

export type DisplayState = AttemptState | State | "not reached" | "visited";

// Share state colors and names across pages.
const colours: Record<DisplayState, string> = {
  queued: "wait",
  paused: "wait",
  creating: "run",
  starting: "run",
  running: "run",
  interrupting: "wait",
  interrupted: "wait",
  succeeded: "done",
  failed: "stop",
  cancelled: "stop",
  "not reached": "flat",
  visited: "flat",
};

export function stateColor(state: DisplayState): string {
  return colours[state];
}

/** Name of a run, step or attempt state; unknown values are shown as received. */
export function stateName(state: string): string {
  const names = stateNames[currentLanguage()];
  return Object.hasOwn(names, state) ? names[state as DisplayState] : state;
}

export function Pill({
  state,
  detail,
}: {
  state: DisplayState;
  detail?: string;
}): ReactElement {
  useLanguage();
  const tones: Record<string, StatusTone> = {
    run: "running",
    wait: "waiting",
    stop: "failure",
    done: "success",
    flat: "neutral",
  };
  return (
    <Status tone={tones[colours[state]]}>
      {detail ? `${stateName(state)} · ${detail}` : stateName(state)}
    </Status>
  );
}

const stateNames = defineMessages({
  en: {
    queued: "queued",
    paused: "paused",
    creating: "creating",
    starting: "starting",
    running: "running",
    interrupting: "interrupting",
    interrupted: "interrupted",
    succeeded: "succeeded",
    failed: "failed",
    cancelled: "cancelled",
    "not reached": "not reached",
    visited: "visited",
  },
  fr: {
    queued: "en attente",
    paused: "en pause",
    creating: "en création",
    starting: "en démarrage",
    running: "en cours",
    interrupting: "en interruption",
    interrupted: "interrompu",
    succeeded: "réussi",
    failed: "en échec",
    cancelled: "annulé",
    "not reached": "non atteint",
    visited: "visité",
  },
});
