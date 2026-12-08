import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
// The design system's typeface, served with the interface rather than from a font service.
import "@fontsource-variable/inter";
// Load base styles before page styles and shared overrides.
import "../styles/ds.css";
import { router } from "./router";
import { queryClient } from "./shell/queries";
import { readTheme, applyTheme } from "./shell/theme";
import { startLanguage } from "../../design-system/src/i18n";

// Apply the theme before rendering to avoid a flash of the wrong colors.
applyTheme(readTheme());
startLanguage("ordos-language");

const root = document.getElementById("root");
if (root === null) {
  throw new Error("Missing #root element in the application HTML");
}
createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
