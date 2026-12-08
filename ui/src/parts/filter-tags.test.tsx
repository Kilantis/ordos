import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { FilterTags } from "./filter-tags";
import type { FilterFieldOption, FilterTag } from "./filter-tags";

afterEach(cleanup);

const fields: FilterFieldOption[] = [
  {
    key: "state",
    label: "State",
    options: [
      { value: "failed", label: "failed" },
      { value: "running", label: "running" },
    ],
  },
  { key: "workflow", label: "Workflow" },
];

function type(value: string): void {
  fireEvent.change(screen.getByRole("combobox", { name: "Filter" }), {
    target: { value },
  });
}
function commit(): void {
  fireEvent.submit(
    screen.getByLabelText("Filter", { exact: true }).closest("form")!,
  );
}

test("a single field:value entry commits as a removable tag", () => {
  const onChange = vi.fn();
  const { rerender } = render(
    <FilterTags fields={fields} tags={[]} onChange={onChange} />,
  );
  type("state:failed");
  commit();
  expect(onChange).toHaveBeenCalledWith([{ field: "state", value: "failed" }]);

  rerender(
    <FilterTags
      fields={fields}
      tags={[{ field: "state", value: "failed" }]}
      onChange={onChange}
    />,
  );
  expect(screen.getByText("State: failed")).toBeDefined();
  fireEvent.click(
    screen.getByRole("button", { name: "Remove filter State:failed" }),
  );
  expect(onChange).toHaveBeenLastCalledWith([]);
});

test("adding a tag for a field already present replaces it, keeping other fields", () => {
  const onChange = vi.fn();
  const tags: FilterTag[] = [
    { field: "state", value: "failed" },
    { field: "workflow", value: "build" },
  ];
  render(<FilterTags fields={fields} tags={tags} onChange={onChange} />);
  type("state:running");
  commit();
  expect(onChange).toHaveBeenCalledWith([
    { field: "workflow", value: "build" },
    { field: "state", value: "running" },
  ]);
});

test("a value that is not one of the field's known options is refused", () => {
  const onChange = vi.fn();
  render(<FilterTags fields={fields} tags={[]} onChange={onChange} />);
  type("state:paused");
  commit();
  expect(onChange).not.toHaveBeenCalled();
  expect(screen.getByRole("alert").textContent).toContain("paused");
});

test("an entry with no colon commits to the field marked default", () => {
  const onChange = vi.fn();
  const withDefault: FilterFieldOption[] = [
    { key: "key", label: "Name", default: true },
    { key: "description", label: "Description" },
  ];
  render(<FilterTags fields={withDefault} tags={[]} onChange={onChange} />);
  type("archive");
  commit();
  expect(onChange).toHaveBeenCalledWith([{ field: "key", value: "archive" }]);
});

test("a value may itself contain a colon; only the first one separates field from value", () => {
  const onChange = vi.fn();
  render(<FilterTags fields={fields} tags={[]} onChange={onChange} />);
  type("workflow:release:2024-01");
  commit();
  expect(onChange).toHaveBeenCalledWith([
    { field: "workflow", value: "release:2024-01" },
  ]);
});
