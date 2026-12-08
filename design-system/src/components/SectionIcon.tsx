import type { ReactElement } from "react";

// Default glyphs for the usual navigation sections. An application with its own
// icon set passes `icon` to NavSection instead of using this.
const paths: Record<string, string> = {
  dashboard: "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  runs: "M5 4v16l13-8Z",
  workflows: "M4 3h6v6H4z M14 15h6v6h-6z M7 9v9h7 M10 6h7v9",
  documents: "M5 3h9l5 5v13H5z M14 3v6h5 M8 13h8 M8 17h6",
  users:
    "M16 21v-3a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v3 M9 10a4 4 0 1 0 0-8 4 4 0 0 0 0 8 M18 3a4 4 0 0 1 0 8 M22 21v-3a4 4 0 0 0-3-3.87",
  settings: "M4 5h16 M4 12h16 M4 19h16 M8 2v6 M16 9v6 M10 16v6",
  roadmap: "M4 6h10 M4 12h16 M4 18h7 M18 4v4 M20 6h-4",
};

export interface SectionIconProps {
  /** Case-insensitive section name; falls back to a neutral glyph. */
  name: string;
  size?: number;
}

export function SectionIcon({
  name,
  size = 18,
}: SectionIconProps): ReactElement {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      <path d={paths[name.toLowerCase()] ?? paths.documents} />
    </svg>
  );
}
