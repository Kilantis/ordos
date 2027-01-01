import { expect, test } from "vitest";
import { screen } from "@testing-library/react";
import { globalFiles, writeFile } from "../api/files";
import { renderPage } from "../testing/render";

test("the page of files lists the folders of the global files", async () => {
  const written = await writeFile(
    globalFiles,
    "files-page/notes.txt",
    new File(["Notes"], "notes.txt"),
  );
  expect(written.ok).toBe(true);
  renderPage("/files");
  expect(await screen.findByRole("region", { name: "Files" })).toBeDefined();
  await screen.findByRole("columnheader", { name: "Key" });
  await screen.findByRole("link", { name: "files-page/" });
});
