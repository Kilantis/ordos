import type { ReactElement, ReactNode } from "react";
import { Failure, Neutral, Running, Success, Waiting } from "./icons";

/** Success green, failure red, execution blue, waiting amber, plus a neutral
 *  tone for values that are not a state. The application supplies the label:
 *  this component never names a domain state itself. */
export type StatusTone =
  "success" | "failure" | "running" | "waiting" | "neutral";

export interface StatusProps {
  tone: StatusTone;
  children: ReactNode;
  /** Replace the default icon, or pass `false` for text only. */
  icon?: ReactNode | false;
  /** Draw the faint tinted pill behind the label. */
  filled?: boolean;
}

const icons: Record<StatusTone, ReactElement> = {
  success: <Success />,
  failure: <Failure />,
  running: <Running />,
  waiting: <Waiting />,
  neutral: <Neutral />,
};

export function Status({
  tone,
  children,
  icon,
  filled = false,
}: StatusProps): ReactElement {
  const glyph = icon === undefined ? icons[tone] : icon;
  return (
    <span
      className={[
        "ds-status",
        `ds-status--${tone}`,
        filled && "ds-status--filled",
      ]
        .filter(Boolean)
        .join(" ")}
    >
      {glyph !== false && <span className="ds-status__icon">{glyph}</span>}
      <span className="ds-status__label">{children}</span>
    </span>
  );
}
