import { expect, test } from "vitest";
import { operationPermissions } from "./api/contract";
import type { OperationId } from "./api/contract";
import { router } from "./router";
import { pageAllowed } from "./shell/permissions";

function holding(permissions: string[]) {
  return (...operations: OperationId[]) =>
    operations.every((operation) => {
      const permission = operationPermissions[operation];
      return permission === null || permissions.includes(permission);
    });
}

test("a definitions page requires reading the draft, the version or the current definitions its address shows", () => {
  const can = holding(["definitions.get"]);
  for (const path of [
    "/workflows",
    "/hook-triggers",
    "/definition-info",
  ] as const) {
    const access = router.routesByPath[path].options.staticData?.access;
    expect(pageAllowed(can, access, {})).toBe(true);
    expect(pageAllowed(can, access, { version: "published" })).toBe(true);
    expect(pageAllowed(can, access, { version: 3 })).toBe(false);
    expect(pageAllowed(can, access, { draft: "d1" })).toBe(false);
  }
  const drafts = holding(["definitions.drafts.get"]);
  const access = router.routesByPath["/workflows"].options.staticData?.access;
  expect(pageAllowed(drafts, access, { draft: "d1" })).toBe(true);
  expect(pageAllowed(drafts, access, {})).toBe(false);
});
