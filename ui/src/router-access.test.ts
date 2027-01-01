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

test("definitions pages check permission for the draft or version in the URL", () => {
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

test("each administration section checks its own read permission", () => {
  const access =
    router.routesByPath["/administration"].options.staticData?.access;
  const status = holding(["project.get"]);
  expect(pageAllowed(status, access, {})).toBe(true);
  expect(pageAllowed(status, access, { section: "execution" })).toBe(false);
  expect(
    pageAllowed(holding(["settings.get"]), access, { section: "execution" }),
  ).toBe(true);
  expect(pageAllowed(status, access, { section: "search-index" })).toBe(false);
  expect(pageAllowed(holding([]), access, { section: "access" })).toBe(true);
  expect(
    pageAllowed(holding(["settings.get"]), access, {
      section: "search-index",
    }),
  ).toBe(true);
});

test("every page of the application declares its access", () => {
  const undeclared = Object.values(router.routesById)
    .filter(
      (route) =>
        route.parentRoute?.id === "/framed" &&
        route.options.component !== undefined &&
        route.options.beforeLoad === undefined &&
        route.options.staticData?.access === undefined,
    )
    .map((route) => route.fullPath);
  expect(undeclared).toEqual([]);
});

test("the Files page accepts permission to list global files or contexts", () => {
  const access = router.routesByPath["/files"].options.staticData?.access;
  expect(pageAllowed(holding([]), access, {})).toBe(false);
  expect(pageAllowed(holding(["files.list"]), access, {})).toBe(true);
  expect(pageAllowed(holding(["contexts.list"]), access, {})).toBe(true);
});

test("only current assets require permission to list versions", () => {
  const access =
    router.routesByPath["/definition-assets"].options.staticData?.access;
  const versions = holding(["definitions.versions.get"]);
  expect(pageAllowed(versions, access, {})).toBe(false);
  expect(pageAllowed(versions, access, { version: 3 })).toBe(true);
  expect(
    pageAllowed(holding(["definitions.drafts.get"]), access, { draft: "d1" }),
  ).toBe(true);
});
