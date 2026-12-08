import { useEffect, useMemo, useState, type ReactElement } from "react";
import {
  Button,
  FilterBar,
  FilterChip,
  FilterMenu,
  Menu,
  Pagination,
  Preview,
  PreviewLayout,
  Properties,
  QuickFilters,
  RowList,
  SearchField,
  SelectionActions,
  Status,
  usePreviewFits,
  type FilterConstraint,
  type StatusTone,
} from "../index";
import { queryRuns, runStateLabels, type DemoRun } from "./fixtures";

const tones: Record<DemoRun["state"], StatusTone> = {
  running: "running",
  waiting: "waiting",
  failed: "failure",
  succeeded: "success",
};

export interface RunsDemoProps {
  /** The page action bar is a slot on AppShell, so the screen hands its actions
   *  up rather than reaching into the shell. */
  onActions: (actions: ReactElement | null) => void;
}

/** Runs list: object cards, a query the screen owns, and a preview beside the
 *  list when there is room for both. */
export function RunsDemo({ onActions }: RunsDemoProps): ReactElement {
  const [search, setSearch] = useState("");
  const [states, setStates] = useState<string[]>([]);
  const [constraints, setConstraints] = useState<FilterConstraint[]>([]);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [selected, setSelected] = useState<string[]>([]);
  const [previewed, setPreviewed] = useState<DemoRun>();
  const { ref, fits } = usePreviewFits();

  const environment = constraints.find((c) => c.field === "environment")?.value;
  const result = useMemo(
    () => queryRuns({ search, states, environment, page, pageSize }),
    [search, states, environment, page, pageSize],
  );

  // Selection is page-scoped: any change to the query or the page clears it.
  useEffect(() => {
    setSelected([]);
  }, [search, states, environment, page, pageSize]);

  useEffect(() => {
    setPage(1);
  }, [search, states, environment, pageSize]);

  useEffect(() => {
    onActions(
      selected.length > 0 ? (
        <SelectionActions
          count={selected.length}
          onClear={() => setSelected([])}
        >
          <Button onClick={() => window.alert(`Stop ${selected.join(", ")}`)}>
            Stop
          </Button>
        </SelectionActions>
      ) : (
        <Button variant="quiet" onClick={() => window.alert("New run")}>
          New run
        </Button>
      ),
    );
    return () => onActions(null);
  }, [onActions, selected]);

  return (
    <PreviewLayout ref={ref}>
      <div>
        <FilterBar
          search={
            <SearchField
              value={search}
              onValueChange={setSearch}
              label="Search runs"
            />
          }
          controls={
            <FilterMenu
              fields={[
                {
                  field: "environment",
                  label: "Environment",
                  options: [
                    { value: "staging", label: "Staging" },
                    { value: "production", label: "Production" },
                    { value: "sandbox", label: "Sandbox" },
                  ],
                },
              ]}
              onAdd={(constraint) =>
                setConstraints((current) => [
                  ...current.filter((c) => c.field !== constraint.field),
                  constraint,
                ])
              }
            />
          }
          chips={constraints.map((constraint) => (
            <FilterChip
              key={constraint.field}
              label={constraint.fieldLabel}
              value={constraint.valueLabel}
              onRemove={() =>
                setConstraints((current) =>
                  current.filter((c) => c.field !== constraint.field),
                )
              }
            />
          ))}
        >
          <QuickFilters
            options={Object.entries(runStateLabels).map(([value, label]) => ({
              value,
              label,
            }))}
            selected={states}
            onChange={setStates}
          />
        </FilterBar>

        <RowList
          rows={result.rows}
          rowKey={(run) => run.id}
          selectable
          selected={selected}
          onSelectionChange={setSelected}
          onRowActivate={fits ? setPreviewed : undefined}
          title={(run) => <a href={`#${run.id}`}>{run.name}</a>}
          context={(run) => `${run.id} · ${run.environment}`}
          status={(run) => (
            <Status tone={tones[run.state]}>{runStateLabels[run.state]}</Status>
          )}
          meta={(run) => (
            <>
              <span>{run.started}</span>
              <span>{run.duration}</span>
            </>
          )}
          actions={(run) => (
            <Menu
              items={[
                {
                  key: "view",
                  label: "View",
                  onSelect: () => setPreviewed(run),
                },
                {
                  key: "stop",
                  label: "Stop run",
                  danger: true,
                  onSelect: () => window.alert(run.id),
                },
              ]}
            />
          )}
        />

        <Pagination
          page={page}
          pageSize={pageSize}
          pageSizeOptions={[10, 25, 50]}
          onPageSizeChange={setPageSize}
          rowCount={result.rows.length}
          hasPrevious={result.hasPrevious}
          hasNext={result.hasNext}
          onPrevious={() => setPage((current) => current - 1)}
          onNext={() => setPage((current) => current + 1)}
        />
      </div>

      {previewed !== undefined && fits && (
        <Preview
          title={previewed.name}
          onClose={() => setPreviewed(undefined)}
          fullPage={<a href={`#${previewed.id}`}>Open full page</a>}
          actions={
            <Button
              variant="danger"
              onClick={() => window.alert(`Stop ${previewed.id}`)}
            >
              Stop run
            </Button>
          }
        >
          <Status tone={tones[previewed.state]} filled>
            {runStateLabels[previewed.state]}
          </Status>
          <Properties
            items={[
              { label: "Identifier", value: previewed.id },
              { label: "Workflow", value: previewed.workflow },
              { label: "Environment", value: previewed.environment },
              { label: "Started", value: previewed.started },
              { label: "Duration", value: previewed.duration },
            ]}
          />
        </Preview>
      )}
    </PreviewLayout>
  );
}
