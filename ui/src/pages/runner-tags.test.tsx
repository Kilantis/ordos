import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { RunnerTags } from "./runner-tags";

afterEach(cleanup);
function Editor() {
  const [tags, setTags] = useState<string[] | undefined>();
  return (
    <>
      <RunnerTags value={tags} inherited={["linux"]} change={setTags} />
      <output aria-label="Saved tags">
        {JSON.stringify(tags) ?? "inherit"}
      </output>
    </>
  );
}
const saved = () => screen.getByLabelText("Saved tags").textContent;

test("runner tags distinguish inheritance, override and an empty list", () => {
  render(<Editor />);
  expect(screen.getByText("linux")).toBeDefined();
  expect(screen.queryByLabelText("Add a runner tag")).toBeNull();
  fireEvent.change(screen.getByLabelText("Runner tags mode"), {
    target: { value: "custom" },
  });
  expect(saved()).toBe('["linux"]');
  const input = screen.getByLabelText("Add a runner tag");
  fireEvent.change(input, { target: { value: "claude" } });
  fireEvent.keyDown(input, { key: "Enter" });
  expect(saved()).toBe('["linux","claude"]');
  fireEvent.click(
    screen.getByRole("button", { name: "Remove runner tag linux" }),
  );
  expect(saved()).toBe('["claude"]');
  fireEvent.keyDown(input, { key: "Backspace" });
  expect(saved(), "an empty list clears the inherited tags").toBe("[]");
  fireEvent.change(screen.getByLabelText("Runner tags mode"), {
    target: { value: "inherit" },
  });
  expect(saved()).toBe("inherit");
});

test("a runner tag is a slug", () => {
  render(<Editor />);
  fireEvent.change(screen.getByLabelText("Runner tags mode"), {
    target: { value: "custom" },
  });
  const input = screen.getByLabelText("Add a runner tag");
  fireEvent.change(input, { target: { value: "GPU large" } });
  fireEvent.keyDown(input, { key: "Enter" });
  expect(screen.getByRole("alert").textContent).toContain("lowercase");
  expect(saved()).toBe('["linux"]');
  fireEvent.change(input, { target: { value: "gpu-large" } });
  fireEvent.blur(input);
  expect(saved()).toBe('["linux","gpu-large"]');
});
