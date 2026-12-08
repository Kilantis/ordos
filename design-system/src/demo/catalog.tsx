import { useState, type ReactElement } from "react";
import {
  Button,
  Card,
  Checkbox,
  Dialog,
  EmptyState,
  ErrorState,
  IconButton,
  LoadingState,
  Menu,
  Notice,
  Picker,
  Properties,
  SectionHeader,
  Status,
  icons,
} from "../index";

/** Illustrative gallery of the shared controls in both themes. */
export function CatalogDemo(): ReactElement {
  const [checked, setChecked] = useState(false);
  const [choice, setChoice] = useState("second");
  const [dialogOpen, setDialogOpen] = useState(false);

  return (
    <div className="demo-stack">
      <Card title="Buttons">
        <div className="demo-row">
          <Button variant="quiet" icon={<icons.More />}>
            Quiet
          </Button>
          <Button>Outline</Button>
          <Button variant="primary">Primary</Button>
          <Button variant="danger">Stop run</Button>
          <Button disabled>Disabled</Button>
          <IconButton label="Close">
            <icons.Close />
          </IconButton>
          <Menu
            items={[
              { key: "view", label: "View" },
              { key: "edit", label: "Edit" },
              { key: "delete", label: "Delete", danger: true },
            ].map((item) => ({ ...item, onSelect: () => undefined }))}
          />
        </div>
      </Card>

      <Card title="States">
        <div className="demo-row">
          <Status tone="success">Succeeded</Status>
          <Status tone="failure">Failed</Status>
          <Status tone="running">Running</Status>
          <Status tone="waiting">Waiting for approval</Status>
          <Status tone="neutral" filled>
            Draft
          </Status>
        </div>
      </Card>

      <Card title="Controls">
        <Checkbox
          label="Selected"
          checked={checked}
          onChange={() => setChecked(!checked)}
        />
        <Checkbox
          label="Partial"
          checked={false}
          indeterminate
          onChange={() => undefined}
        />
        <div style={{ maxWidth: 280, marginTop: 12 }}>
          <Picker
            id="catalog-picker"
            aria-label="Example choice"
            value={choice}
            onValueChange={setChoice}
            options={[
              { value: "first", label: "First option" },
              { value: "second", label: "Second option" },
              {
                value: "third",
                label: "Third option",
                description: "With a description",
              },
            ]}
          />
        </div>
      </Card>

      <Card title="Feedback">
        <SectionHeader
          title="Collection states"
          description="Each one says something different."
        />
        <LoadingState />
        <EmptyState
          title="No runs yet"
          description="Runs appear here once a workflow starts."
        />
        <ErrorState
          title="The list could not be loaded"
          onRetry={() => undefined}
        />
        <Notice tone="info">
          Inline messages sit in the page, not over it.
        </Notice>
      </Card>

      <Card title="Detail">
        <Properties
          columns={2}
          items={[
            { label: "Identifier", value: "run-014" },
            { label: "Workflow", value: "release" },
            { label: "Environment", value: "production" },
            { label: "Duration", value: "12 min" },
          ]}
        />
        <Button onClick={() => setDialogOpen(true)}>Open a dialog</Button>
        <Dialog
          open={dialogOpen}
          title="A dialog"
          onClose={() => setDialogOpen(false)}
          footer={
            <Button variant="primary" onClick={() => setDialogOpen(false)}>
              Understood
            </Button>
          }
        >
          Escape, the backdrop and the close button all take the same path out.
        </Dialog>
      </Card>
    </div>
  );
}
