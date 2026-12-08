import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { Field } from "./Field";
import { NumberWithUnit } from "./NumberWithUnit";

describe("Field", () => {
  it("connects the label, the help and the error to the control", () => {
    render(
      <Field
        id="duration"
        label="Maximum duration"
        hint="Whole minutes."
        error="Out of range."
      >
        {(control) => <input {...control} />}
      </Field>,
    );

    const input = screen.getByLabelText(/Maximum duration/);
    expect(input.getAttribute("aria-invalid")).toBe("true");
    const described = input.getAttribute("aria-describedby")?.split(" ") ?? [];
    const text = described.map(
      (id) => document.getElementById(id)?.textContent,
    );
    expect(text).toEqual(["Whole minutes.", "Out of range."]);
  });

  it("keeps the unit announced with the number", () => {
    render(
      <Field id="timeout" label="Maximum duration" hint="Whole minutes.">
        {(control) => (
          <NumberWithUnit
            {...control}
            unit="min"
            value="30"
            onValueChange={() => undefined}
          />
        )}
      </Field>,
    );

    const input = screen.getByLabelText("Maximum duration") as HTMLInputElement;
    expect(input.getAttribute("inputmode")).toBe("numeric");
    const described = (input.getAttribute("aria-describedby") ?? "").split(" ");
    expect(
      described.map((id) => document.getElementById(id)?.textContent),
    ).toEqual(["min", "Whole minutes."]);
  });
});
