import { expect, test } from "vitest";
import { screen } from "@testing-library/react";
import { renderPage } from "../testing/render";

test("objects browser loads the project catalog through the operator API", async () => {
  renderPage("/files?scope=project");
  const browser = await screen.findByRole("region", { name: "Objects" });
  expect(browser).toBeDefined();
  await screen.findByRole("columnheader", { name: "Name" });
  expect(screen.queryByText("Unable to load this data")).toBeNull();
});
