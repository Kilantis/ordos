import { describe, expect, it } from "vitest";
import { selectionState, toggleAll, toggleRow } from "./selection";

describe("selection", () => {
  it("reports the state of the page that is displayed", () => {
    expect(selectionState([], ["a", "b"])).toBe("none");
    expect(selectionState(["a"], ["a", "b"])).toBe("some");
    expect(selectionState(["a", "b"], ["a", "b"])).toBe("all");
    expect(selectionState(["a"], [])).toBe("none");
  });

  it("selects and clears the loaded page only", () => {
    expect(toggleAll([], ["a", "b"])).toEqual(["a", "b"]);
    expect(toggleAll(["a", "b"], ["a", "b"])).toEqual([]);
    // Keys from another page are left alone rather than silently dropped.
    expect(toggleAll(["z"], ["a", "b"])).toEqual(["z", "a", "b"]);
  });

  it("toggles one row", () => {
    expect(toggleRow(["a"], "b")).toEqual(["a", "b"]);
    expect(toggleRow(["a", "b"], "a")).toEqual(["b"]);
  });
});
