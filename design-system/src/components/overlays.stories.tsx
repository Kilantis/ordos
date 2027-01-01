import { useState } from "react";
import { Button } from "./Button";
import { ConfirmDialog, Dialog } from "./Dialog";
import { Field } from "./Field";
import { FormPanel } from "./FormPanel";
import { Menu } from "./Menu";
import { Preview, PreviewLayout } from "./Preview";
import { Properties } from "./Properties";

export const RowMenu = () => (
  <div style={{ display: "flex", justifyContent: "end", width: 320 }}>
    <Menu
      items={[
        { key: "view", label: "View", onSelect: () => undefined },
        { key: "rerun", label: "Run again", onSelect: () => undefined },
        {
          key: "stop",
          label: "Stop run",
          danger: true,
          onSelect: () => undefined,
        },
      ]}
    />
  </div>
);

export const Confirmation = () => {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="danger" onClick={() => setOpen(true)}>
        Stop run
      </Button>
      <ConfirmDialog
        open={open}
        title="Stop this run?"
        description="The run stops immediately and its remaining steps do not execute."
        confirmLabel="Stop the run"
        tone="danger"
        onCancel={() => setOpen(false)}
        onConfirm={() => setOpen(false)}
      />
    </>
  );
};

export const Panel = () => {
  const [open, setOpen] = useState(false);
  const [savedNote, setSavedNote] = useState("");
  const [note, setNote] = useState("");
  const [confirm, setConfirm] = useState(false);
  const dirty = note !== savedNote;

  function beforeClose(): boolean {
    if (!dirty) return true;
    setConfirm(true);
    return false;
  }

  return (
    <>
      <Button onClick={() => setOpen(true)}>Edit access</Button>
      <FormPanel
        open={open}
        title="Edit access"
        dirty={dirty}
        beforeClose={beforeClose}
        onClose={() => setOpen(false)}
        footer={
          <>
            <Button
              onClick={() => {
                if (beforeClose()) setOpen(false);
              }}
            >
              Cancel
            </Button>
            <Button
              variant="primary"
              onClick={() => {
                setSavedNote(note);
                setOpen(false);
              }}
            >
              Save
            </Button>
          </>
        }
      >
        <Field id="story-note" label="Note">
          {(control) => (
            <input
              {...control}
              value={note}
              onChange={(event) => setNote(event.target.value)}
            />
          )}
        </Field>
      </FormPanel>
      <ConfirmDialog
        open={confirm}
        title="Discard changes?"
        description="The note has not been saved."
        confirmLabel="Discard changes"
        cancelLabel="Keep editing"
        tone="danger"
        onCancel={() => setConfirm(false)}
        onConfirm={() => {
          setConfirm(false);
          setNote(savedNote);
          setOpen(false);
        }}
      />
    </>
  );
};

export const SidePreview = () => {
  const [open, setOpen] = useState(true);
  return (
    <PreviewLayout>
      <div style={{ padding: 16 }}>
        <p>The list narrows to make room for the preview.</p>
        <Button onClick={() => setOpen(true)}>Open the preview</Button>
      </div>
      {open && (
        <Preview
          title="Build atlas"
          onClose={() => setOpen(false)}
          onPrevious={() => undefined}
          onNext={() => undefined}
          fullPage={<a href="#run">Open full page</a>}
        >
          <Properties
            items={[
              { label: "Identifier", value: "run-014" },
              { label: "Environment", value: "production" },
            ]}
          />
        </Preview>
      )}
    </PreviewLayout>
  );
};

export const PlainDialog = () => {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button onClick={() => setOpen(true)}>Open</Button>
      <Dialog
        open={open}
        title="About this dialog"
        onClose={() => setOpen(false)}
        footer={
          <Button variant="primary" onClick={() => setOpen(false)}>
            Understood
          </Button>
        }
      >
        Press Escape, click outside the dialog or use the Close button.
      </Dialog>
    </>
  );
};
