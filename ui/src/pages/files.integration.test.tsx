import { expect, test } from "vitest";
import { screen } from "@testing-library/react";
import { objectWrite } from "../api/objects";
import { renderPage } from "../testing/render";

test("objects browser loads the project catalog through the operator API", async () => {
  const written = await objectWrite(
    { scope: "project" },
    "files-page/notes.txt",
    new File(["Notes"], "notes.txt"),
  );
  expect(written.ok).toBe(true);
  renderPage("/files?scope=project");
  expect(await screen.findByRole("region", { name: "Objects" })).toBeDefined();
  await screen.findByRole("columnheader", { name: "Name" });
  await screen.findByRole("link", { name: /files-page/ });
});
