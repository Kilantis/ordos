import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { ComputeEditor } from "./compute";
import { declaredCompute, type ComputeResources } from "../api/compute";

afterEach(cleanup);
function Editor() {
  const [compute, setCompute] = useState<ComputeResources | undefined>();
  return (
    <>
      <ComputeEditor
        value={compute}
        inherited={{ limits: { memory: "4Gi" } }}
        change={setCompute}
      />
      <output aria-label="Declared compute">
        {JSON.stringify(declaredCompute(compute)) ?? "inherit"}
      </output>
    </>
  );
}
test("compute amounts are edited one by one and show inherited values", () => {
  render(<Editor />);
  const memoryLimit = screen.getByLabelText("Memory limit") as HTMLInputElement;
  expect(memoryLimit.placeholder).toBe("4Gi");
  fireEvent.change(screen.getByLabelText("CPU request"), {
    target: { value: "500m" },
  });
  fireEvent.change(memoryLimit, { target: { value: "8Gi" } });
  expect(screen.getByLabelText("Declared compute").textContent).toBe(
    '{"requests":{"cpu":"500m"},"limits":{"memory":"8Gi"}}',
  );
  fireEvent.change(memoryLimit, { target: { value: "" } });
  fireEvent.change(screen.getByLabelText("CPU request"), {
    target: { value: "" },
  });
  expect(screen.getByLabelText("Declared compute").textContent).toBe("inherit");
});
