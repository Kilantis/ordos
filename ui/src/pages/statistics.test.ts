import { expect, test } from "vitest";
import { categoryQuantity } from "./statistics";
import type { UsageGroup } from "../api/api";

test("model categories include every captured tariff without rounding large quantities", () => {
  const group: UsageGroup = {
    key: "model",
    runCount: 2,
    usage: {
      counts: {},
      costs: {},
      tokens: "9007199254741000",
      unpricedTokens: "0",
      lines: [
        {
          model: "model",
          category: "input",
          quantity: "9007199254740993",
          pricePerMillion: "1",
          currency: "USD",
        },
        {
          model: "model",
          category: "input",
          quantity: "7",
          pricePerMillion: "2",
          currency: "USD",
        },
        { model: "model", category: "output", quantity: "4" },
      ],
    },
  };
  expect(categoryQuantity(group, "input")).toBe("9007199254741000");
  expect(categoryQuantity(group, "output")).toBe("4");
  expect(categoryQuantity(group, "cache-write")).toBe("—");
});
