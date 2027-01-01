import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { Pagination } from "./Pagination";

describe("Pagination", () => {
  it("shows no total when the server did not supply one", () => {
    const { container } = render(
      <Pagination
        pageSize={20}
        rowCount={20}
        hasPrevious={false}
        hasNext
        onPrevious={() => undefined}
        onNext={() => undefined}
      />,
    );

    expect(container.textContent).toContain("20 rows");
    expect(container.textContent).not.toContain("of");
    expect(
      (screen.getByRole("button", { name: "Previous" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });

  it("shows a range and a total when both are known", () => {
    const { container } = render(
      <Pagination
        page={2}
        pageSize={20}
        rowCount={20}
        total={137}
        hasPrevious
        hasNext
        onPrevious={() => undefined}
        onNext={() => undefined}
      />,
    );

    expect(container.textContent).toContain("21–40 of 137");
  });
});

it("uses the singular for one row and respects a custom label", () => {
  const props = {
    pageSize: 20,
    rowCount: 1,
    hasPrevious: true,
    hasNext: false,
    onPrevious: () => undefined,
    onNext: () => undefined,
  };
  const { rerender } = render(<Pagination {...props} />);
  expect(screen.getByText("1 row")).toBeTruthy();
  rerender(<Pagination {...props} labels={{ rows: "result" }} />);
  expect(screen.getByText("1 result")).toBeTruthy();
});
