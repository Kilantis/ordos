import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { UsageDetails } from "./usage";

afterEach(cleanup);

test("measurements remain visible without model usage", () => {
  render(
    <UsageDetails
      usage={{
        costs: {},
        tokens: "0",
        unpricedTokens: "0",
        lines: [],
        counts: { tests: "42" },
      }}
    />,
  );
  expect(screen.getByRole("region", { name: "Measurements" })).toBeDefined();
  expect(screen.getByText("42")).toBeDefined();
  expect(screen.queryByText("No usage reported.")).toBeNull();
});

test("model details preserve decimal quantities and distinguish unpriced tokens", () => {
  render(
    <UsageDetails
      usage={{
        costs: {},
        tokens: "9007199254740993",
        unpricedTokens: "9007199254740993",
        counts: {},
        lines: [
          {
            model: "test",
            category: "input",
            quantity: "9007199254740993",
            pricePerMillion: "0.123456789",
            currency: "USD",
          },
        ],
      }}
    />,
  );
  expect(screen.getByText("9007199254740993 tokens")).toBeDefined();
  expect(screen.getByText("0.123456789 USD / 1M tokens")).toBeDefined();
  expect(screen.getByText("Not priced")).toBeDefined();
});
