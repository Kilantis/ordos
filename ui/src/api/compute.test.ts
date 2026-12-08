import { expect, test } from "vitest";
import { declaredCompute, describeCompute, inheritCompute } from "./compute";

test("each declared amount replaces the inherited one", () => {
  const base = {
    requests: { cpu: "500m", memory: "1Gi" },
    limits: { memory: "2Gi" },
  };
  const child = {
    requests: { memory: "512Mi", cpu: "" },
    limits: { disk: "10Gi" },
  };
  expect(inheritCompute(base, child)).toEqual({
    requests: { cpu: "500m", memory: "512Mi" },
    limits: { memory: "2Gi", disk: "10Gi" },
  });
  expect(inheritCompute(undefined, undefined)).toBeUndefined();
});

test("empty amounts are not declared", () => {
  expect(
    declaredCompute({ requests: { cpu: " " }, limits: {} }),
  ).toBeUndefined();
  expect(declaredCompute({ limits: { cpu: " 2 ", memory: "" } })).toEqual({
    limits: { cpu: "2" },
  });
});

test("the summary lists request and limit per amount", () => {
  expect(
    describeCompute({
      requests: { cpu: "500m", memory: "1Gi" },
      limits: { cpu: "2", disk: "20Gi" },
    }),
  ).toBe("CPU 500m–2, memory request 1Gi, disk limit 20Gi");
  expect(describeCompute(undefined)).toBe("");
});
