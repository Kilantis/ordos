import type { ReactElement } from "react";
import { objectsPage } from "../api/objects";
import type { ApiResult } from "../api/http";
import { errorMessage } from "../api/errors";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import { usePermissions } from "../shell/permissions";
import { assetsLocation, assetsReadPermission } from "./definitions-tabs";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

type Target = { draft: string } | { version: number };

const pageSize = 1000;
const maxPages = 20;

type AssetState = { etag: string; mode: number };

// Read content hashes and permissions. A listing sorted by size
// lists every key, not the top-level folders.
export async function readAssetStates(
  target: Target,
): Promise<ApiResult<Map<string, AssetState>>> {
  const states = new Map<string, AssetState>();
  let cursor: string | undefined;
  for (let page = 0; page < maxPages; page++) {
    const answer = await objectsPage(
      assetsLocation(target),
      { sort: "size" },
      cursor,
      pageSize,
    );
    if (!answer.ok) return answer;
    for (const object of answer.value.items)
      states.set(object.key, { etag: object.etag, mode: object.mode });
    cursor = answer.value.next;
    if (!cursor) break;
  }
  if (cursor)
    return {
      ok: false,
      error: { code: "LIMIT_EXCEEDED", message: "Too many assets to compare completely." },
    };
  return { ok: true, value: states };
}

// The asset files added, changed and removed between two sets of assets;
// without `before`, every file is added.
export function AssetChanges({
  before,
  after,
}: {
  before?: Target;
  after: Target;
}): ReactElement | null {
  const text = useMessages(messages);
  const can = usePermissions();
  const allowed =
    can(assetsReadPermission(after)) === true &&
    (before === undefined || can(assetsReadPermission(before)) === true);
  const earlier = useApiQuery(
    ["objects", "states", before],
    () => readAssetStates(before!),
    () => false,
    !allowed || before === undefined,
  );
  const later = useApiQuery(
    ["objects", "states", after],
    () => readAssetStates(after),
    () => false,
    !allowed,
  );
  if (!allowed) return null;
  const failed = [earlier, later].find((answer) => answer && !answer.ok);
  let body: ReactElement;
  if (failed && !failed.ok)
    body = <Note error>{errorMessage(failed.error)}</Note>;
  else if (!later?.ok || (before !== undefined && !earlier?.ok))
    body = <Note>{text.reading}</Note>;
  else {
    const old = earlier?.ok ? earlier.value : new Map<string, AssetState>();
    const now = later.value;
    const added = [...now.keys()].filter((key) => !old.has(key));
    const changed = [...now.keys()].filter(
      (key) => old.has(key) &&
        (old.get(key)!.etag !== now.get(key)!.etag ||
          old.get(key)!.mode !== now.get(key)!.mode),
    );
    const removed = [...old.keys()].filter((key) => !now.has(key));
    body =
      added.length + changed.length + removed.length === 0 ? (
        <Note>{text.none}</Note>
      ) : (
        <>
          <p className="dc-summary">
            {text.summary(added.length, changed.length, removed.length)}
          </p>
          {(
            [
              ["added", added],
              ["modified", changed],
              ["removed", removed],
            ] as const
          ).map(
            ([change, keys]) =>
              keys.length > 0 && (
                <div key={change} className="dc-assets" data-change={change}>
                  <h4>{text[change]}</h4>
                  <ul>
                    {keys.map((key) => (
                      <li key={key}>
                        <code>{key}</code>
                      </li>
                    ))}
                  </ul>
                </div>
              ),
          )}
        </>
      );
  }
  return (
    <section className="dc-kind" aria-label={text.assets}>
      <h3>{text.assets}</h3>
      {body}
    </section>
  );
}

const messages = defineMessages({
  en: {
    assets: "Assets",
    reading: "Reading the assets…",
    none: "No asset changes.",
    summary: (added: number, changed: number, removed: number) =>
      `${added} added, ${changed} changed, ${removed} removed.`,
    added: "Added",
    modified: "Changed",
    removed: "Removed",
  },
  fr: {
    assets: "Assets",
    reading: "Lecture des assets…",
    none: "Aucun asset modifié.",
    summary: (added, changed, removed) =>
      `${added} ajouté${added > 1 ? "s" : ""}, ${changed} modifié${changed > 1 ? "s" : ""}, ${removed} retiré${removed > 1 ? "s" : ""}.`,
    added: "Ajoutés",
    modified: "Modifiés",
    removed: "Retirés",
  },
});
