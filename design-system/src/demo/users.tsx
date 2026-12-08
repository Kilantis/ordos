import { useEffect, useMemo, useState, type ReactElement } from "react";
import {
  Button,
  ConfirmDialog,
  DisplayMenu,
  FilterBar,
  FormPanel,
  Field,
  Menu,
  Picker,
  SearchField,
  SelectionActions,
  Status,
  Table,
  type Sort,
} from "../index";
import { queryUsers, roleLabels, type DemoUser } from "./fixtures";

export interface UsersDemoProps {
  onActions: (actions: ReactElement | null) => void;
}

/** Users: comparable values, so rows rather than cards. Sorting is a query the
 *  screen sends; the table renders the page it is given. */
export function UsersDemo({ onActions }: UsersDemoProps): ReactElement {
  const [search, setSearch] = useState("");
  const [sort, setSort] = useState<Sort>({ field: "name", direction: "asc" });
  const [selected, setSelected] = useState<string[]>([]);
  const [density, setDensity] = useState<"comfortable" | "compact">(
    "comfortable",
  );
  const [editing, setEditing] = useState<DemoUser>();
  const [role, setRole] = useState<DemoUser["role"]>("reader");
  const [dirty, setDirty] = useState(false);
  const [confirmDiscard, setConfirmDiscard] = useState(false);

  const result = useMemo(() => queryUsers({ search, sort }), [search, sort]);

  useEffect(() => {
    setSelected([]);
  }, [search, sort]);

  useEffect(() => {
    onActions(
      selected.length > 0 ? (
        <SelectionActions
          count={selected.length}
          onClear={() => setSelected([])}
        >
          <Button
            onClick={() => window.alert(`Suspend ${selected.join(", ")}`)}
          >
            Suspend
          </Button>
        </SelectionActions>
      ) : (
        <Button variant="quiet" onClick={() => window.alert("Invite a user")}>
          Invite a user
        </Button>
      ),
    );
    return () => onActions(null);
  }, [onActions, selected]);

  function edit(user: DemoUser): void {
    setEditing(user);
    setRole(user.role);
    setDirty(false);
  }

  function beforeClose(): boolean {
    if (!dirty) return true;
    setConfirmDiscard(true);
    return false;
  }

  return (
    <>
      <FilterBar
        search={
          <SearchField
            value={search}
            onValueChange={setSearch}
            label="Search users"
          />
        }
        controls={
          <DisplayMenu
            density={density}
            onDensityChange={setDensity}
            sortOptions={[
              { field: "name", label: "Name" },
              { field: "role", label: "Role" },
            ]}
            sort={sort}
            onSortChange={setSort}
          />
        }
      />

      <Table
        caption="Users"
        density={density}
        rows={result.rows}
        rowKey={(user) => user.id}
        selectable
        selected={selected}
        onSelectionChange={setSelected}
        sort={sort}
        onSortChange={setSort}
        columns={[
          {
            key: "name",
            header: "Name",
            sortable: true,
            cell: (user) => <a href={`#${user.id}`}>{user.name}</a>,
          },
          {
            key: "email",
            header: "Address",
            cell: (user) => user.email,
            secondary: true,
          },
          {
            key: "role",
            header: "Role",
            sortable: true,
            cell: (user) => roleLabels[user.role],
          },
          {
            key: "status",
            header: "Status",
            cell: (user) => (
              <Status
                tone={
                  user.status === "suspended"
                    ? "failure"
                    : user.status === "invited"
                      ? "waiting"
                      : "success"
                }
              >
                {user.status}
              </Status>
            ),
          },
          {
            key: "lastSeen",
            header: "Last seen",
            cell: (user) => user.lastSeen,
            secondary: true,
          },
        ]}
        rowActions={(user) => (
          <Menu
            items={[
              { key: "edit", label: "Edit access", onSelect: () => edit(user) },
              {
                key: "suspend",
                label: "Suspend account",
                danger: true,
                onSelect: () => window.alert(user.id),
              },
            ]}
          />
        )}
      />

      <FormPanel
        open={editing !== undefined}
        title={editing === undefined ? "" : `Access for ${editing.name}`}
        dirty={dirty}
        beforeClose={beforeClose}
        onClose={() => setEditing(undefined)}
        footer={
          <>
            <Button
              onClick={() => {
                if (beforeClose()) setEditing(undefined);
              }}
            >
              Cancel
            </Button>
            <Button variant="primary" onClick={() => setEditing(undefined)}>
              Save
            </Button>
          </>
        }
      >
        <Field
          id="demo-role"
          label="Role"
          hint="Roles here are illustrative, not an IAM specification."
        >
          {(control) => (
            <Picker
              {...control}
              value={role}
              onValueChange={(next) => {
                setRole(next);
                setDirty(true);
              }}
              options={Object.entries(roleLabels).map(([value, label]) => ({
                value: value as DemoUser["role"],
                label,
              }))}
            />
          )}
        </Field>
      </FormPanel>

      <ConfirmDialog
        open={confirmDiscard}
        title="Discard changes?"
        description="The access change has not been saved."
        confirmLabel="Discard changes"
        cancelLabel="Keep editing"
        tone="danger"
        onCancel={() => setConfirmDiscard(false)}
        onConfirm={() => {
          setConfirmDiscard(false);
          setDirty(false);
          setEditing(undefined);
        }}
      />
    </>
  );
}
