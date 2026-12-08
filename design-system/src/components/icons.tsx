import type { ReactElement, SVGProps } from "react";

// A small stroked icon set at the 16px reference size. Applications are free to
// pass their own icons anywhere a component accepts an `icon` node; these exist
// so shared controls have a default that matches the rest of the system.

type IconProps = SVGProps<SVGSVGElement> & { size?: number };

function Icon({ size = 16, children, ...rest }: IconProps): ReactElement {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      {...rest}
    >
      {children}
    </svg>
  );
}

export const ChevronDown = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="m6 9 6 6 6-6" />
  </Icon>
);

export const ChevronRight = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="m9 6 6 6-6 6" />
  </Icon>
);

export const ChevronLeft = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="m15 6-6 6 6 6" />
  </Icon>
);

export const ChevronUp = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="m6 15 6-6 6 6" />
  </Icon>
);

export const Check = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="m4 12 5 5L20 6" />
  </Icon>
);

export const Close = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M6 6l12 12M18 6 6 18" />
  </Icon>
);

export const More = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <circle cx="5" cy="12" r="1.4" fill="currentColor" stroke="none" />
    <circle cx="12" cy="12" r="1.4" fill="currentColor" stroke="none" />
    <circle cx="19" cy="12" r="1.4" fill="currentColor" stroke="none" />
  </Icon>
);

export const Search = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <circle cx="11" cy="11" r="6" />
    <path d="m20 20-3.6-3.6" />
  </Icon>
);

export const Filter = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M4 6h16M7 12h10M10 18h4" />
  </Icon>
);

export const Display = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M3 6h4m4 0h10M3 12h10m4 0h4M3 18h4m4 0h10M7 3v6m6 0v6M7 15v6" />
  </Icon>
);

export const Menu = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M3 6h18M3 12h18M3 18h18" />
  </Icon>
);

export const Star = ({
  filled = false,
  ...p
}: IconProps & { filled?: boolean }): ReactElement => (
  <Icon fill={filled ? "currentColor" : "none"} {...p}>
    <path d="m12 3.6 2.6 5.3 5.9.9-4.3 4.1 1 5.8-5.2-2.7-5.2 2.7 1-5.8L3.5 9.8l5.9-.9Z" />
  </Icon>
);

export const Expand = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M9 3H3v6M3 3l7 7M15 21h6v-6M21 21l-7-7" />
  </Icon>
);

export const Running = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <circle cx="12" cy="12" r="8" />
    <path d="M12 8v4l3 2" />
  </Icon>
);

export const Waiting = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M12 3.5 21 19H3Z" />
    <path d="M12 10v4M12 17h.01" />
  </Icon>
);

export const Success = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <circle cx="12" cy="12" r="8" />
    <path d="m8.5 12 2.5 2.5L15.5 9.5" />
  </Icon>
);

export const Failure = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <circle cx="12" cy="12" r="8" />
    <path d="M9 9l6 6M15 9l-6 6" />
  </Icon>
);

export const Neutral = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <circle cx="12" cy="12" r="8" />
    <path d="M8.5 12h7" />
  </Icon>
);

export const Info = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <circle cx="12" cy="12" r="8" />
    <path d="M12 11v5M12 8h.01" />
  </Icon>
);

export const Sun = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />
  </Icon>
);

export const Moon = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8Z" />
  </Icon>
);

export const Empty = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M4 7h16v12H4z" />
    <path d="M4 11h16M9 7V5h6v2" />
  </Icon>
);

export const Plus = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M12 5v14M5 12h14" />
  </Icon>
);

export const Refresh = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M20 11a8 8 0 0 0-14.3-4.9L4 8" />
    <path d="M4 4v4h4" />
    <path d="M4 13a8 8 0 0 0 14.3 4.9L20 16" />
    <path d="M20 20v-4h-4" />
  </Icon>
);

export const Upload = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M12 16V4M7 9l5-5 5 5" />
    <path d="M4 20h16" />
  </Icon>
);

export const Download = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M12 4v12M7 11l5 5 5-5" />
    <path d="M4 20h16" />
  </Icon>
);

export const Pencil = (p: IconProps): ReactElement => (
  <Icon {...p}>
    <path d="M15.5 4.5l4 4L8 20H4v-4z" />
  </Icon>
);
