# Interface rules

The operator interface uses [Sienna](https://github.com/Kilantis/sienna), the
design system shared with ordos-board. Its
[presentation guidelines](https://github.com/Kilantis/sienna/blob/main/GUIDELINES.md)
define the layout, navigation, collections, drawers, forms, tokens and states.
This page lists the rules specific to ordos.

## Navigation

- Top bar: account menu and light/dark switch on the right. Account actions are
  change password and sign out.
- Keep routes bookmarkable and breadcrumbs navigable. Opening a workflow
  navigates to its editor; Overview has no Start run action.

## Lists and editing

- Selecting a filter field and entering its value creates a `field:value` tag.
  Conditions combine with AND; removing a tag removes its condition.
- Sort columns that support ordering, including object key and size.
- Put pagination at the bottom right with a page-size choice: 20, 50, 100,
  200. Large lists use server pagination.
- IAM assignments always use the drawer to add or remove roles. Role detail
  shows its permissions and provides a searchable permission picker when
  editing a custom role.

## Content

- Knowledge and Memories list each entry's key and summary, with its last
  change. A state appears only when it differs from the usual one: excluded,
  behind global memory or not indexed.
- Workflow diagrams reserve room for labels. Labels, connectors and nodes
  stay aligned during resizing and zoom, without overlapping.

## IAM menu

Use this order: Users, Service accounts, Identity federations, IAM, Roles. Each
has its own `/iam/...` route. IAM lists role assignments; accounts,
authentication keys, federation configuration and role definitions remain
separate resources.
