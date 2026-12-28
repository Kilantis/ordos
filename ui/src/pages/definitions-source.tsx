// All the definitions shown as one YAML text, one document per workflow,
// endpoint, variables file and project file. A draft's text can be
// edited: saving replaces its definitions with those of the text.
import { useEffect, useMemo, useState } from "react";
import type { ReactElement } from "react";
import { useLocation, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { getDraft, saveDraft } from "../api/api";
import type { Definitions } from "../api/api";
import { draftErrorMessage, errorMessage } from "../api/errors";
import { Note } from "../parts/note";
import { useIdentityId, useAllowed } from "../shell/permissions";
import { useEditorActions, useLeaveGuard } from "./definitions-actions";
import { DefinitionsBar } from "./definitions-bar";
import { rememberDraft } from "./definitions-sync";
import { DefinitionsTabBar } from "./definitions-tabs";
import { useDefinitionsView, versionSearch } from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import { definitionsYAML, readDefinitionsYAML } from "./definitions-yaml";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./definitions-source.css";

export function DefinitionsSource({
  version,
}: {
  version?: VersionParam;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const me = useIdentityId();
  const view = useDefinitionsView(version);
  const navigate = useNavigate();
  // The page the text was opened from, which Back returns to.
  const from = useLocation({
    select: (location) =>
      (
        location.state as typeof location.state & {
          definitionsFrom?: string;
        }
      ).definitionsFrom,
  });
  const queryClient = useQueryClient();
  // The text being edited, with the draft revision it started from.
  const [edit, setEdit] = useState<{ text: string; etag: string }>();
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<{
    text: string;
    error: boolean;
  }>();

  useEffect(() => {
    if (view.redirect)
      void navigate({
        to: "/definition-source",
        search: {},
        replace: true,
      });
  }, [view.redirect, navigate]);

  const draft = view.choice === "draft" ? view.draft : undefined;
  const editable =
    draft !== undefined && !view.readOnly && !!can("save-definitions-draft");
  const shownText = useMemo(
    () => (view.shown ? definitionsYAML(view.shown) : ""),
    [view.shown],
  );
  const value = edit?.text ?? shownText;
  const dirty = edit !== undefined && edit.text !== shownText;
  let problem: string | undefined;
  let parsed: Definitions | undefined;
  if (dirty)
    try {
      parsed = readDefinitionsYAML(value);
    } catch (error) {
      problem = error instanceof Error ? error.message : String(error);
    }

  function reset(): void {
    setEdit(undefined);
    setMessage(undefined);
  }

  async function save(): Promise<boolean> {
    if (!draft || saving || !edit) return false;
    if (!parsed) return false;
    setSaving(true);
    setMessage(undefined);
    try {
      const current = await getDraft(draft.id);
      if (!current.ok) {
        setMessage({ text: errorMessage(current.error), error: true });
        return false;
      }
      if (!current.value) {
        setMessage({ text: text.draftGone, error: true });
        return false;
      }
      if (current.value.etag !== edit.etag) {
        setMessage({ text: text.changedMeanwhile, error: true });
        return false;
      }
      const saved = await saveDraft(draft.id, parsed, current.value.etag);
      if (!saved.ok) {
        setMessage({
          text: draftErrorMessage(saved.error, me),
          error: true,
        });
        return false;
      }
      rememberDraft(queryClient, saved.value);
      setEdit(undefined);
      setMessage({ text: text.saved, error: false });
      return true;
    } finally {
      setSaving(false);
    }
  }

  useEditorActions({
    dirty: editable && dirty,
    saving,
    blocked: problem,
    state: editable && dirty ? text.unsaved : undefined,
    editable,
    save: () => void save(),
    cancel: reset,
  });
  const leaveGuard = useLeaveGuard(editable && dirty, save, reset);

  if (!view.loaded || !view.shown)
    return view.error ? (
      <Note error>{view.error}</Note>
    ) : (
      <Note>{text.reading}</Note>
    );

  function go(next: VersionParam | undefined, changes = false): void {
    void navigate(
      changes
        ? {
            to: "/workflows",
            search: { workflow: "", ...versionSearch(next), changes: true },
          }
        : {
            to: "/definition-source",
            search: versionSearch(next),
            state: (state) => ({ ...state, definitionsFrom: from }),
          },
    );
  }

  return (
    <>
      {leaveGuard}
      <DefinitionsBar
        view={view}
        setVersion={(next) => go(next)}
        changes={false}
        setChanges={(open) => open && go(version, true)}
        unsaved={dirty}
        reset={reset}
        crumbs={[{ key: "source", label: text.title }]}
        back={() =>
          void (from?.startsWith("/")
            ? navigate({ href: from })
            : navigate({
                to: "/workflows",
                search: { workflow: "", ...versionSearch(version) },
              }))
        }
      />
      <DefinitionsTabBar />
      <section className="definitions-source" aria-label={text.title}>
        <p className="definitions-source__intro">
          {editable ? text.introEdit : text.intro}
        </p>
        {message && (
          <p
            className={message.error ? "draft-bar__failure" : "sub"}
            role={message.error ? "alert" : "status"}
          >
            {message.text}
          </p>
        )}
        <textarea
          aria-label={text.title}
          spellCheck={false}
          readOnly={!editable || saving}
          value={value}
          onChange={(event) =>
            setEdit({
              text: event.target.value,
              etag: edit?.etag ?? draft?.etag ?? "",
            })
          }
        />
        {problem && (
          <p className="ds-field__error" role="alert">
            {problem}
          </p>
        )}
      </section>
    </>
  );
}

const messages = defineMessages({
  en: {
    title: "All as YAML",
    intro:
      "Every workflow, endpoint, the variables, experiments and project prompts of the definitions shown, one YAML document each, as in a project folder.",
    introEdit:
      "Every workflow, endpoint, the variables, experiments and project prompts of the draft, one YAML document each. Saving replaces the draft's definitions with those of this text; its assets do not change.",
    reading: "Reading the definitions…",
    unsaved: "Unsaved changes",
    saved: "Draft saved.",
    draftGone: "The draft no longer exists.",
    changedMeanwhile:
      "The draft changed since this text was opened: reload the page, then apply your changes again.",
  },
  fr: {
    title: "Tout en YAML",
    intro:
      "Tous les workflows, endpoints, variables, expériences et prompts du projet des définitions affichées, un document YAML chacun, comme dans un dossier de projet.",
    introEdit:
      "Tous les workflows, endpoints, variables, expériences et prompts du projet du brouillon, un document YAML chacun. L'enregistrement remplace les définitions du brouillon par celles de ce texte ; ses assets ne changent pas.",
    reading: "Lecture des définitions…",
    unsaved: "Modifications non enregistrées",
    saved: "Brouillon enregistré.",
    draftGone: "Le brouillon n'existe plus.",
    changedMeanwhile:
      "Le brouillon a changé depuis l'ouverture de ce texte : rechargez la page, puis refaites vos modifications.",
  },
});
