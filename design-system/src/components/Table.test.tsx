import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { Table, type Sort } from "./Table";

const rows = [
  { id: "b", name: "Beta" },
  { id: "a", name: "Alpha" },
  { id: "c", name: "Gamma" },
];

const columns = [
  {
    key: "name",
    header: "Name",
    sortable: true,
    cell: (row: (typeof rows)[number]) => row.name,
  },
];

describe("Table", () => {
  it("renders the page in the order it was given", () => {
    render(<Table rows={rows} rowKey={(row) => row.id} columns={columns} />);
    const cells = screen.getAllByRole("cell").map((cell) => cell.textContent);
    expect(cells).toEqual(["Beta", "Alpha", "Gamma"]);
  });

  it("keeps bulk selection separate from the previewed row", () => {
    render(
      <Table
        rows={rows}
        rowKey={(row) => row.id}
        columns={columns}
        selectable
        selected={["a"]}
        isRowSelected={(row) => row.id === "b" || row.id === "a"}
        onSelectionChange={() => {}}
      />,
    );
    const checkboxes = screen.getAllByRole("checkbox") as HTMLInputElement[];
    expect(checkboxes[1].checked).toBe(false);
    expect(checkboxes[2].checked).toBe(true);
  });

  it("sorts through a real button and reports the server field", () => {
    const onSortChange = vi.fn();
    render(
      <Table
        rows={rows}
        rowKey={(row) => row.id}
        columns={columns}
        onSortChange={onSortChange}
      />,
    );

    const header = screen.getByRole("button", { name: /Name/ });
    fireEvent.click(header);
    expect(onSortChange).toHaveBeenCalledWith({
      field: "name",
      direction: "asc",
    });

    // The rows do not move: only the query changed.
    expect(screen.getAllByRole("cell").map((cell) => cell.textContent)).toEqual(
      ["Beta", "Alpha", "Gamma"],
    );
  });

  it("reverses the direction on the column already sorted", () => {
    const onSortChange = vi.fn();
    const sort: Sort = { field: "name", direction: "asc" };
    render(
      <Table
        rows={rows}
        rowKey={(row) => row.id}
        columns={columns}
        sort={sort}
        onSortChange={onSortChange}
      />,
    );

    expect(
      screen.getAllByRole("columnheader")[0].getAttribute("aria-sort"),
    ).toBe("ascending");
    fireEvent.click(screen.getByRole("button", { name: /Name/ }));
    expect(onSortChange).toHaveBeenCalledWith({
      field: "name",
      direction: "desc",
    });
  });

  it("selects the loaded page only, with a partial state in between", () => {
    const onSelectionChange = vi.fn();
    const { rerender } = render(
      <Table
        rows={rows}
        rowKey={(row) => row.id}
        columns={columns}
        selectable
        selected={[]}
        onSelectionChange={onSelectionChange}
      />,
    );

    const selectPage = screen.getByRole("checkbox", {
      name: "Select all rows on this page",
    });
    fireEvent.click(selectPage);
    expect(onSelectionChange).toHaveBeenCalledWith(["b", "a", "c"]);

    rerender(
      <Table
        rows={rows}
        rowKey={(row) => row.id}
        columns={columns}
        selectable
        selected={["b"]}
        onSelectionChange={onSelectionChange}
      />,
    );
    expect(
      (
        screen.getByRole("checkbox", {
          name: "Select all rows on this page",
        }) as HTMLInputElement
      ).indeterminate,
    ).toBe(true);
  });

  it("does not activate the row when a control inside it is used", () => {
    const onRowActivate = vi.fn();
    render(
      <Table
        rows={rows}
        rowKey={(row) => row.id}
        columns={[
          {
            key: "name",
            header: "Name",
            cell: (row) => <a href="#x">{row.name}</a>,
          },
        ]}
        onRowActivate={onRowActivate}
      />,
    );

    fireEvent.click(screen.getByRole("link", { name: "Beta" }));
    expect(onRowActivate).not.toHaveBeenCalled();

    fireEvent.click(screen.getAllByRole("row")[1]);
    expect(onRowActivate).toHaveBeenCalledWith(
      rows[0],
      screen.getAllByRole("row")[1],
    );
  });
});

it("offers every server sort and direction on mobile without reordering rows", () => {
  const original = window.matchMedia;
  window.matchMedia = (query) => {
    // Keep the list's methods: they live on its prototype.
    const list = original(query);
    Object.defineProperty(list, "matches", { value: true });
    return list;
  };
  try {
    const onSortChange = vi.fn();
    render(
      <Table
        rows={rows}
        rowKey={(row) => row.id}
        columns={columns}
        sort={{ field: "name", direction: "asc" }}
        onSortChange={onSortChange}
      />,
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Sort: Name (sorted ascending)" }),
    );
    fireEvent.click(
      screen.getByRole("menuitem", { name: "Name — sorted descending" }),
    );
    expect(onSortChange).toHaveBeenCalledWith({
      field: "name",
      direction: "desc",
    });
    expect(screen.getAllByRole("cell").map((cell) => cell.textContent)).toEqual(
      ["Beta", "Alpha", "Gamma"],
    );
  } finally {
    window.matchMedia = original;
  }
});

it("resizes a column with the keyboard without sorting or changing the rows", () => {
  const onSortChange = vi.fn();
  render(
    <Table
      rows={rows}
      rowKey={(row) => row.id}
      columns={columns}
      onSortChange={onSortChange}
    />,
  );
  const handle = screen.getByRole("separator", { name: "Resize column Name" });
  const table = screen.getByRole("table");
  vi.spyOn(table, "getBoundingClientRect").mockReturnValue({
    width: 300,
  } as DOMRect);
  vi.spyOn(
    screen.getByRole("columnheader"),
    "getBoundingClientRect",
  ).mockReturnValue({ width: 300 } as DOMRect);
  fireEvent.keyDown(handle, { key: "ArrowRight" });
  expect(handle.getAttribute("aria-valuenow")).toBe("316");
  expect((table as HTMLElement).style.width).toBe("316px");
  expect(onSortChange).not.toHaveBeenCalled();
  expect(screen.getAllByRole("cell").map((cell) => cell.textContent)).toEqual([
    "Beta",
    "Alpha",
    "Gamma",
  ]);
  fireEvent.keyDown(handle, { key: "Home" });
  expect((table as HTMLElement).style.width).toBe("");
});
