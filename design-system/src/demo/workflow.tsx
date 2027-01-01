import { useEffect, useState, type ReactElement } from "react";
import {
  Button,
  Card,
  Disclosure,
  Field,
  NumberWithUnit,
  Notice,
  PageHeader,
  Picker,
  Tabs,
} from "../index";

export interface WorkflowDemoProps {
  onActions: (actions: ReactElement | null) => void;
}

/** A long form lives on a real page: tabs for General/Steps, conditional
 *  fields, collapsible steps and an explicit unsaved-changes state. */
export function WorkflowDemo({ onActions }: WorkflowDemoProps): ReactElement {
  const [tab, setTab] = useState("general");
  const [saved, setSaved] = useState({
    trigger: "schedule",
    schedule: "daily",
    timeout: "30",
    steps: ["script", "script", "approval"],
  });
  const [draft, setDraft] = useState(saved);
  const { trigger, schedule, timeout, steps } = draft;
  const dirty = trigger !== saved.trigger || schedule !== saved.schedule ||
    timeout !== saved.timeout || steps.some((step, i) => step !== saved.steps[i]);

  const invalid =
    Number(timeout) < 1 || Number(timeout) > 1440 || !/^\d+$/.test(timeout);

  useEffect(() => {
    onActions(
      <>
        <Button onClick={() => setDraft(saved)}>Cancel</Button>
        <Button
          variant="primary"
          disabled={invalid}
          onClick={() => setSaved(draft)}
        >
          Save workflow
        </Button>
      </>,
    );
    return () => onActions(null);
  }, [onActions, invalid, draft, saved]);

  return (
    <>
      <PageHeader
        title="Release workflow"
        meta={<span>Draft · last saved 17 September 2026</span>}
      />
      {dirty && (
        <Notice tone="warning">There are unsaved changes on this page.</Notice>
      )}
      <Tabs
        label="Workflow sections"
        active={tab}
        onChange={setTab}
        tabs={[
          { key: "general", label: "General" },
          { key: "steps", label: "Steps", badge: 3 },
        ]}
      >
        {tab === "general" ? (
          <Card title="Execution">
            <Field id="wf-trigger" label="Trigger">
              {(control) => (
                <Picker
                  {...control}
                  value={trigger}
                  onValueChange={(trigger) => setDraft({ ...draft, trigger })}
                  options={[
                    { value: "schedule", label: "On a schedule" },
                    { value: "manual", label: "Manually" },
                    { value: "event", label: "On an event" },
                  ]}
                />
              )}
            </Field>

            {/* Conditional fields appear only for the chosen type. */}
            {trigger === "schedule" && (
              <Field id="wf-schedule" label="Frequency">
                {(control) => (
                  <Picker
                    {...control}
                    value={schedule}
                    onValueChange={(schedule) => setDraft({ ...draft, schedule })}
                    options={[
                      { value: "hourly", label: "Every hour" },
                      { value: "daily", label: "Every day" },
                      { value: "weekly", label: "Every week" },
                    ]}
                  />
                )}
              </Field>
            )}

            <Field
              id="wf-timeout"
              label="Maximum duration"
              hint="Whole minutes, from 1 to 1440 in this demonstration."
              error={
                invalid
                  ? "Enter a whole number of minutes between 1 and 1440."
                  : undefined
              }
            >
              {(control) => (
                <NumberWithUnit
                  {...control}
                  unit="min"
                  value={timeout}
                  onValueChange={(timeout) => setDraft({ ...draft, timeout })}
                />
              )}
            </Field>
          </Card>
        ) : (
          <>
            {["Check out sources", "Run tests", "Await approval"].map(
              (step, index) => (
                <Disclosure
                  key={step}
                  title={`${index + 1}. ${step}`}
                  defaultOpen={index === 0}
                >
                  <Field id={`step-${index}-kind`} label="Step type">
                    {(control) => (
                      <Picker
                        {...control}
                        value={steps[index]}
                        onValueChange={(kind) => setDraft({
                          ...draft,
                          steps: steps.map((step, i) => i === index ? kind : step),
                        })}
                        options={[
                          { value: "script", label: "Script" },
                          { value: "approval", label: "Human approval" },
                        ]}
                      />
                    )}
                  </Field>
                </Disclosure>
              ),
            )}
          </>
        )}
      </Tabs>
    </>
  );
}
