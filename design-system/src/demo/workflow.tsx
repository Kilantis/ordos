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
  const [trigger, setTrigger] = useState("schedule");
  const [schedule, setSchedule] = useState("daily");
  const [timeout, setTimeoutValue] = useState("30");
  const [dirty, setDirty] = useState(false);

  const invalid =
    Number(timeout) < 1 || Number(timeout) > 1440 || !/^\d+$/.test(timeout);

  useEffect(() => {
    onActions(
      <>
        <Button onClick={() => setDirty(false)}>Cancel</Button>
        <Button
          variant="primary"
          disabled={invalid}
          onClick={() => setDirty(false)}
        >
          Save workflow
        </Button>
      </>,
    );
    return () => onActions(null);
  }, [onActions, invalid]);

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
                  onValueChange={(value) => {
                    setTrigger(value);
                    setDirty(true);
                  }}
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
                    onValueChange={(value) => {
                      setSchedule(value);
                      setDirty(true);
                    }}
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
                  onValueChange={(value) => {
                    setTimeoutValue(value);
                    setDirty(true);
                  }}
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
                        value={index === 2 ? "approval" : "script"}
                        onValueChange={() => setDirty(true)}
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
