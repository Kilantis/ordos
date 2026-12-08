import { useState } from "react";
import { FilterBar, FilterChip, FilterMenu } from "./FilterBar";
import { DisplayMenu } from "./DisplayMenu";
import { Menu } from "./Menu";
import { Pagination } from "./Pagination";
import { QuickFilters } from "./QuickFilters";
import { RowList } from "./RowList";
import { SearchField } from "./SearchField";
import { Status } from "./Status";
import { Table, type Sort } from "./Table";

const rows = [
  { id: "u-1", name: "Nora Moreau", role: "Administrator", status: "active" },
  { id: "u-2", name: "Ilan Bertrand", role: "Editor", status: "invited" },
  { id: "u-3", name: "Mei Tanaka", role: "Reader", status: "suspended" },
];

export const SortableTable = () => {
  const [sort, setSort] = useState<Sort>({ field: "name", direction: "asc" });
  const [selected, setSelected] = useState<string[]>([]);
  return (
    <Table
      rows={rows}
      rowKey={(row) => row.id}
      sort={sort}
      onSortChange={setSort}
      selectable
      selected={selected}
      onSelectionChange={setSelected}
      columns={[
        {
          key: "name",
          header: "Name",
          sortable: true,
          cell: (row) => <a href="#row">{row.name}</a>,
        },
        {
          key: "role",
          header: "Role",
          sortable: true,
          cell: (row) => row.role,
        },
        {
          key: "status",
          header: "Status",
          cell: (row) => (
            <Status tone={row.status === "suspended" ? "failure" : "success"}>
              {row.status}
            </Status>
          ),
        },
      ]}
      rowActions={(row) => (
        <Menu
          items={[
            {
              key: "view",
              label: "View",
              onSelect: () => window.alert(row.id),
            },
          ]}
        />
      )}
    />
  );
};

export const Cards = () => {
  const [selected, setSelected] = useState<string[]>([]);
  return (
    <RowList
      rows={rows}
      rowKey={(row) => row.id}
      selectable
      selected={selected}
      onSelectionChange={setSelected}
      onRowActivate={(row) => window.alert(`Preview ${row.id}`)}
      title={(row) => <a href="#row">{row.name}</a>}
      context={(row) => row.id}
      status={(row) => <Status tone="running">{row.status}</Status>}
      meta={() => <span>17 September 2026</span>}
      actions={(row) => (
        <Menu
          items={[
            {
              key: "view",
              label: "View",
              onSelect: () => window.alert(row.id),
            },
          ]}
        />
      )}
    />
  );
};

export const Filters = () => {
  const [search, setSearch] = useState("");
  const [states, setStates] = useState<string[]>([]);
  const [environment, setEnvironment] = useState<{
    value: string;
    label: string;
  }>();
  return (
    <FilterBar
      search={
        <SearchField
          value={search}
          onValueChange={setSearch}
          label="Search runs"
        />
      }
      controls={
        <>
          <FilterMenu
            fields={[
              {
                field: "environment",
                label: "Environment",
                options: [
                  { value: "staging", label: "Staging" },
                  { value: "production", label: "Production" },
                ],
              },
            ]}
            onAdd={(constraint) =>
              setEnvironment({
                value: constraint.value,
                label: constraint.valueLabel,
              })
            }
          />
          <DisplayMenu
            density="comfortable"
            onDensityChange={() => undefined}
          />
        </>
      }
      chips={
        environment !== undefined && (
          <FilterChip
            label="Environment"
            value={environment.label}
            onRemove={() => setEnvironment(undefined)}
          />
        )
      }
    >
      <QuickFilters
        options={[
          { value: "running", label: "Running" },
          { value: "failed", label: "Failed" },
          { value: "succeeded", label: "Succeeded" },
        ]}
        selected={states}
        onChange={setStates}
      />
    </FilterBar>
  );
};

export const CursorPagination = () => (
  <Pagination
    pageSize={20}
    pageSizeOptions={[20, 50]}
    onPageSizeChange={() => undefined}
    rowCount={20}
    hasPrevious
    hasNext
    onPrevious={() => undefined}
    onNext={() => undefined}
  />
);

export const PagedWithTotal = () => (
  <Pagination
    page={2}
    pageSize={20}
    rowCount={20}
    total={137}
    hasPrevious
    hasNext
    onPrevious={() => undefined}
    onNext={() => undefined}
  />
);
