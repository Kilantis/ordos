import { useState } from "react";
import { Button } from "./Button";
import { Checkbox } from "./Checkbox";
import { Field } from "./Field";
import { IconButton } from "./IconButton";
import { NumberWithUnit } from "./NumberWithUnit";
import { Picker } from "./Picker";
import { SearchField } from "./SearchField";
import { Status } from "./Status";
import { Close, More } from "./icons";

export const Buttons = () => (
  <div
    style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}
  >
    <Button variant="quiet" icon={<More />}>
      New run
    </Button>
    <Button>Cancel</Button>
    <Button variant="primary">Save</Button>
    <Button variant="danger">Stop run</Button>
    <Button disabled>Unavailable</Button>
    <IconButton label="Close">
      <Close />
    </IconButton>
  </div>
);

export const Statuses = () => (
  <div style={{ display: "flex", gap: 12, flexWrap: "wrap" }}>
    <Status tone="success">Succeeded</Status>
    <Status tone="failure">Failed</Status>
    <Status tone="running">Running</Status>
    <Status tone="waiting">Waiting for approval</Status>
    <Status tone="neutral" filled>
      Draft
    </Status>
  </div>
);

export const Fields = () => {
  const [name, setName] = useState("atlas-release");
  const [duration, setDuration] = useState("30");
  const [role, setRole] = useState("editor");
  const [agreed, setAgreed] = useState(false);
  const invalid = !/^\d+$/.test(duration);

  return (
    <div style={{ maxWidth: 360 }}>
      <Field
        id="story-name"
        label="Name"
        hint="Shown in the runs list."
        required
      >
        {(control) => (
          <input
            {...control}
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
        )}
      </Field>
      <Field
        id="story-duration"
        label="Maximum duration"
        hint="Whole minutes."
        error={invalid ? "Enter a whole number of minutes." : undefined}
      >
        {(control) => (
          <NumberWithUnit
            {...control}
            unit="min"
            value={duration}
            onValueChange={setDuration}
          />
        )}
      </Field>
      <Field id="story-role" label="Role">
        {(control) => (
          <Picker
            {...control}
            value={role}
            onValueChange={setRole}
            options={[
              { value: "administrator", label: "Administrator" },
              { value: "editor", label: "Editor" },
              {
                value: "reader",
                label: "Reader",
                description: "Read-only access",
              },
            ]}
          />
        )}
      </Field>
      <Checkbox
        label="Notify on failure"
        checked={agreed}
        onChange={() => setAgreed(!agreed)}
      />
    </div>
  );
};

export const Search = () => {
  const [value, setValue] = useState("");
  return (
    <div style={{ maxWidth: 320 }}>
      <SearchField value={value} onValueChange={setValue} label="Search runs" />
    </div>
  );
};
