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

test("an administration section requires the read it shows", () => {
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
  // Memories and knowledge declare theirs with their own permission change.
  const pending = [
    "/knowledge",
    "/knowledge/$key",
    "/memories",
    "/memories/new",
    "/memories/$key",
  ];
  const undeclared = Object.values(router.routesById)
    .filter(
      (route) =>
        route.parentRoute?.id === "/framed" &&
        route.options.component !== undefined &&
        route.options.beforeLoad === undefined &&
        route.options.staticData?.access === undefined &&
        !pending.includes(route.fullPath),
    )
    .map((route) => route.fullPath);
  expect(undeclared).toEqual([]);
});

test("object search works across scopes and browsing needs a listing", () => {
  const access = router.routesByPath["/files"].options.staticData?.access;
  expect(pageAllowed(holding([]), access, {})).toBe(false);
  expect(
    pageAllowed(holding(["objects.search"]), access, {
      scope: "assets",
      q: "log",
    }),
  ).toBe(true);
  expect(
    pageAllowed(holding(["assets.objects.list"]), access, {
      scope: "assets",
      q: "log",
    }),
  ).toBe(false);
  expect(pageAllowed(holding(["runs.objects.list"]), access, {})).toBe(true);
});

test("current assets need the version list, a numbered version does not", () => {
  const access =
    router.routesByPath["/definition-assets"].options.staticData?.access;
  const versions = holding(["definitions.versions.get"]);
  expect(pageAllowed(versions, access, {})).toBe(false);
  expect(pageAllowed(versions, access, { version: 3 })).toBe(true);
  expect(
    pageAllowed(holding(["definitions.drafts.get"]), access, { draft: "d1" }),
  ).toBe(true);
});
