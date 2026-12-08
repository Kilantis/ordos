// Public entry point of the shared design system.
//
// Styles are imported separately, once per application:
//   import "@kilantis/sienna/styles";          // tokens, base, components, shell
//   import "@kilantis/sienna/styles/legacy";   // optional compatibility aliases

export { Button } from "./components/Button";
export type { ButtonProps, ButtonVariant } from "./components/Button";
export { IconButton } from "./components/IconButton";
export type { IconButtonProps } from "./components/IconButton";
export { Status } from "./components/Status";
export type { StatusProps, StatusTone } from "./components/Status";
export { Field } from "./components/Field";
export type { FieldProps, FieldControl } from "./components/Field";
export { Checkbox } from "./components/Checkbox";
export type { CheckboxProps } from "./components/Checkbox";
export { NumberWithUnit } from "./components/NumberWithUnit";
export type { NumberWithUnitProps } from "./components/NumberWithUnit";
export { SearchField } from "./components/SearchField";
export type { SearchFieldProps } from "./components/SearchField";
export { Picker } from "./components/Picker";
export type { PickerProps, PickerOption } from "./components/Picker";
export { Avatar } from "./components/Avatar";
export type { AvatarProps } from "./components/Avatar";
export { SectionIcon } from "./components/SectionIcon";
export type { SectionIconProps } from "./components/SectionIcon";

export { AppShell } from "./components/AppShell";
export type { AppShellProps, AppShellLabels } from "./components/AppShell";
export { Breadcrumbs } from "./components/Breadcrumbs";
export type {
  BreadcrumbsProps,
  BreadcrumbItem,
  BreadcrumbLinkProps,
} from "./components/Breadcrumbs";
export {
  Navigation,
  NavSection,
  NavItem,
  useNavigationState,
} from "./components/Navigation";
export type {
  NavigationProps,
  NavSectionProps,
  NavItemProps,
  NavItemLinkProps,
} from "./components/Navigation";
export { AccountMenu } from "./components/AccountMenu";
export type { AccountMenuProps } from "./components/AccountMenu";
export { ThemeToggle } from "./components/ThemeToggle";
export type { ThemeToggleProps, Theme } from "./components/ThemeToggle";
export { LanguageMenu } from "./components/LanguageMenu";

export { PageHeader } from "./components/PageHeader";
export type { PageHeaderProps } from "./components/PageHeader";
export { SectionHeader } from "./components/SectionHeader";
export type { SectionHeaderProps } from "./components/SectionHeader";
export { SelectionActions } from "./components/SelectionActions";
export type { SelectionActionsProps } from "./components/SelectionActions";
export { Card } from "./components/Card";
export type { CardProps } from "./components/Card";

export { Table } from "./components/Table";
export type { TableProps, TableLabels, Column, Sort } from "./components/Table";
export { RowList } from "./components/RowList";
export type { RowListProps, RowListLabels } from "./components/RowList";
export { FilterBar, FilterChip, FilterMenu } from "./components/FilterBar";
export type {
  FilterBarProps,
  FilterChipProps,
  FilterMenuProps,
  FilterField,
  FilterFieldOption,
  FilterConstraint,
} from "./components/FilterBar";
export { DisplayMenu } from "./components/DisplayMenu";
export type {
  DisplayMenuProps,
  DisplayMenuLabels,
  DisplayColumn,
  Density,
} from "./components/DisplayMenu";
export { QuickFilters } from "./components/QuickFilters";
export type {
  QuickFiltersProps,
  QuickFilterOption,
} from "./components/QuickFilters";
export { Pagination } from "./components/Pagination";
export type {
  PaginationProps,
  PaginationLabels,
} from "./components/Pagination";
export { selectionState, toggleRow, toggleAll } from "./components/selection";
export type { PageSelection } from "./components/selection";

export { Menu } from "./components/Menu";
export type { MenuProps, MenuItem, MenuTriggerProps } from "./components/Menu";
export { Popover } from "./components/Popover";
export type { PopoverProps, PopoverTriggerProps } from "./components/Popover";
export { Dialog, ConfirmDialog } from "./components/Dialog";
export type {
  DialogProps,
  ConfirmDialogProps,
  CloseReason,
} from "./components/Dialog";
export { FormPanel } from "./components/FormPanel";
export type { FormPanelProps, FormPanelLabels } from "./components/FormPanel";
export { Preview, PreviewLayout, usePreviewFits } from "./components/Preview";
export type {
  PreviewProps,
  PreviewLayoutProps,
  PreviewLabels,
} from "./components/Preview";

export {
  EmptyState,
  LoadingState,
  ErrorState,
  Notice,
} from "./components/states";
export type {
  EmptyStateProps,
  LoadingStateProps,
  ErrorStateProps,
  NoticeProps,
  NoticeTone,
} from "./components/states";

export { Tabs, tabId } from "./components/Tabs";
export type { TabsProps, Tab } from "./components/Tabs";
export { Disclosure } from "./components/Disclosure";
export type { DisclosureProps } from "./components/Disclosure";
export { Properties } from "./components/Properties";
export type { PropertiesProps, PropertyItem } from "./components/Properties";

export * as icons from "./components/icons";

export { FilterTags } from "./components/FilterTags";
export type { FilterTagField, FilterTag } from "./components/FilterTags";

export { FileDropzone } from "./components/FileDropzone";

export { RoleSelect } from "./components/RoleSelect";

export {
  defineMessages,
  startLanguage,
  setLanguage,
  currentLanguage,
  currentLocale,
  useLanguage,
  useMessages,
} from "./i18n";
export type { Language, Messages } from "./i18n";
