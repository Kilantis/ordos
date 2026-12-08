import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { Table } from "./Table";
import { RowList } from "./RowList";
import { Menu } from "./Menu";

test.each(["table", "list"])("%s previews are keyboard accessible without intercepting nested links", kind => {
  const activate = vi.fn();
  const row = { id: "one" };
  const title = () => <a href="#details">Details</a>;
  render(kind === "table"
    ? <Table rows={[row]} rowKey={r => r.id} columns={[{ key: "title", header: "Title", cell: title }]} onRowActivate={activate} />
    : <RowList rows={[row]} rowKey={r => r.id} title={title} onRowActivate={activate} />);
  const link = screen.getByRole("link");
  const item = link.closest(kind === "table" ? "tr" : "li")!;
  expect(item.getAttribute("tabindex")).toBe("0");
  fireEvent.keyDown(item, { key: "Enter" });
  fireEvent.keyDown(item, { key: " " });
  expect(activate).toHaveBeenCalledTimes(2);
  fireEvent.keyDown(link, { key: "Enter" });
  expect(activate).toHaveBeenCalledTimes(2);
});

test.each(["table", "list"])("%s does not activate a row through its portalled menu", kind => {
  const activate = vi.fn();
  const row = { id: "one" };
  const actions = () => <Menu header={<span>Row actions</span>} items={[
    { key: "view", label: "View details", onSelect: vi.fn() },
  ]} />;
  render(kind === "table"
    ? <Table rows={[row]} rowKey={r => r.id} columns={[{ key: "title", header: "Title", cell: r => r.id }]} rowActions={actions} onRowActivate={activate} />
    : <RowList rows={[row]} rowKey={r => r.id} title={r => r.id} actions={actions} onRowActivate={activate} />);

  fireEvent.click(screen.getByRole("button", { name: "More actions" }));
  fireEvent.click(screen.getByText("Row actions"));
  fireEvent.click(screen.getByRole("menu"));
  expect(activate).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("one"));
  expect(activate).toHaveBeenCalledOnce();
});
