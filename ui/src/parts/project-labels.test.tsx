import { render, screen } from "@testing-library/react";
import { expect, onTestFinished, test } from "vitest";
import { setLanguage } from "../../../design-system/src/i18n";
import { scopeLabel } from "../pages/entry-card";
import { OriginTag } from "../prompts/origin";
import { destinationNames } from "../shell/navigation";
import { locationLabel } from "./resource-location";

test("French project labels agree across navigation, resources and prompts", () => {
  onTestFinished(() => setLanguage("en"));
  setLanguage("fr");
  expect(destinationNames.fr.project).toBe("Projet");
  expect(scopeLabel({ kind: "project" })).toBe("Projet");
  expect(locationLabel({ scope: "project" })).toBe("Projet");
  render(<OriginTag origin="project" />);
  expect(screen.getByText("Projet")).toBeTruthy();
});
