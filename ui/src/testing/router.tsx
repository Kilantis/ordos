import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import type { ReactElement } from "react";

// A minimal router context for a unit test that renders a component using
// useBlocker/useRouter (the shared drawer does, to guard navigation away
// from unsaved edits) without pulling in the application's own route tree
// or shell.
export function withRouter(element: ReactElement): ReactElement {
  const root = createRootRoute({ component: () => element });
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  return <RouterProvider router={router} />;
}
