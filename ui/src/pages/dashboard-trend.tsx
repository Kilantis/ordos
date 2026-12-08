import { useState } from "react";
import type { ReactElement } from "react";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import {
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

export interface TrendPoint {
  key: string;
  /** Short axis label, such as "mar." or "14 h". */
  label: string;
  /** Full label for the tooltip and the table. */
  title: string;
  succeeded: number;
  failed: number;
  tokens: number;
}

// Columns count ended runs on the left scale; the line counts thousands of
// tokens on the right scale. Both scales share the same four gridlines.
export function Trend({ points }: { points: TrendPoint[] }): ReactElement {
  const text = useMessages(messages);
  const [active, setActive] = useState<number>();
  const runTicks = ticks(
    Math.max(...points.map((point) => point.succeeded + point.failed), 0),
    1,
  );
  const tokenTicks = ticks(
    Math.max(...points.map((point) => point.tokens / 1000), 0),
  );
  const runScaleMax = runTicks.at(-1)!;
  const tokenScaleMax = tokenTicks.at(-1)!;
  const labelEvery = Math.ceil(points.length / 10);
  const shown = active === undefined ? undefined : points[active];
  const center = (index: number) => ((index + 0.5) / points.length) * 100;
  const height = (point: TrendPoint) =>
    (point.tokens / 1000 / tokenScaleMax) * 100;
  // The tooltip opens away from the nearer edge so it stays inside the chart.
  const tooltipSide =
    active === undefined
      ? undefined
      : active < points.length / 2
        ? { left: `calc(${center(active)}% + 12px)` }
        : { right: `calc(${100 - center(active)}% + 12px)` };
  const line = points
    .map((point, index) => `${index + 0.5},${100 - height(point)}`)
    .join(" ");
  const number = (value: number) =>
    value.toLocaleString(currentLocale(), { maximumFractionDigits: 1 });

  return (
    <div className="trend">
      <ul className="trend__legend" aria-label={text.legend}>
        <li>
          <i className="trend__swatch trend__swatch--succeeded" />
          {text.succeeded}
        </li>
        <li>
          <i className="trend__swatch trend__swatch--failed" />
          {text.failed}
        </li>
        <li>
          <i className="trend__swatch trend__swatch--tokens" />
          {text.tokensThousands}
        </li>
      </ul>
      <div className="trend__plot">
        <div className="trend__grid" aria-hidden="true">
          {runTicks.map((tick, index) => (
            <span
              key={tick}
              style={{ bottom: `${(tick / runScaleMax) * 100}%` }}
            >
              <em>{number(tick)}</em>
              <em>{number(tokenTicks[index])}</em>
            </span>
          ))}
        </div>
        <div className="trend__columns" role="list" aria-label={text.runsPlot}>
          {points.map((point, index) => (
            <div
              key={point.key}
              className="trend__column"
              role="listitem"
              tabIndex={0}
              aria-label={text.point(
                point.title,
                point.succeeded,
                point.failed,
                point.tokens.toLocaleString(currentLocale()),
              )}
              data-active={active === index || undefined}
              onPointerEnter={() => setActive(index)}
              onPointerLeave={() => setActive(undefined)}
              onFocus={() => setActive(index)}
              onBlur={() => setActive(undefined)}
            >
              <span className="trend__stack">
                {point.failed > 0 && (
                  <i
                    className="trend__bar trend__bar--failed"
                    style={{ height: `${(point.failed / runScaleMax) * 100}%` }}
                  />
                )}
                {point.succeeded > 0 && (
                  <i
                    className="trend__bar trend__bar--succeeded"
                    style={{
                      height: `${(point.succeeded / runScaleMax) * 100}%`,
                    }}
                  />
                )}
              </span>
            </div>
          ))}
        </div>
        <svg
          className="trend__line"
          viewBox={`0 0 ${points.length} 100`}
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          <polyline points={line} />
        </svg>
        {points.map((point, index) => (
          <i
            key={point.key}
            className="trend__dot"
            data-active={active === index || undefined}
            style={{ left: `${center(index)}%`, bottom: `${height(point)}%` }}
          />
        ))}
        {shown !== undefined && (
          <div className="trend__tooltip" role="status" style={tooltipSide}>
            <strong>{shown.title}</strong>
            <span>
              <i className="trend__key trend__key--succeeded" />
              <b>{shown.succeeded}</b> {text.succeeded}
            </span>
            <span>
              <i className="trend__key trend__key--failed" />
              <b>{shown.failed}</b> {text.failed}
            </span>
            <span>
              <i className="trend__key trend__key--tokens" />
              <b>{shown.tokens.toLocaleString(currentLocale())}</b>{" "}
              {text.tokensUnit}
            </span>
          </div>
        )}
      </div>
      <div className="trend__axis" aria-hidden="true">
        {points.map((point, index) => (
          <span key={point.key}>
            {index % labelEvery === 0 ? point.label : ""}
          </span>
        ))}
      </div>
      <Disclosure title={text.table}>
        <table className="tbl trend__table">
          <thead>
            <tr>
              <th>{text.period}</th>
              <th className="r">{text.succeeded}</th>
              <th className="r">{text.failed}</th>
              <th className="r">{text.tokens}</th>
            </tr>
          </thead>
          <tbody>
            {points.map((point) => (
              <tr key={point.key}>
                <td>{point.title}</td>
                <td className="r">{point.succeeded}</td>
                <td className="r">{point.failed}</td>
                <td className="r">
                  {point.tokens.toLocaleString(currentLocale())}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Disclosure>
    </div>
  );
}

/** Zero and three round steps covering the largest value. */
export function ticks(largest: number, minimumStep = 0): number[] {
  const rough = Math.max(largest / 3, minimumStep) || 1;
  const power = 10 ** Math.floor(Math.log10(rough));
  const step = [1, 2, 5, 10]
    .map((factor) => factor * power)
    .find((one) => one >= rough)!;
  return [0, step, 2 * step, 3 * step];
}

const messages = defineMessages({
  en: {
    legend: "Legend",
    succeeded: "Succeeded",
    failed: "Failed",
    tokens: "Tokens",
    tokensThousands: "Tokens (k)",
    tokensUnit: "tokens",
    runsPlot: "Ended runs",
    table: "Chart data",
    period: "Period",
    point: (title: string, succeeded: number, failed: number, tokens: string) =>
      `${title}: ${succeeded} succeeded, ${failed} failed, ${tokens} tokens`,
  },
  fr: {
    legend: "Légende",
    succeeded: "Réussis",
    failed: "Échoués",
    tokens: "Tokens",
    tokensThousands: "Tokens (k)",
    tokensUnit: "tokens",
    runsPlot: "Runs terminés",
    table: "Données du graphique",
    period: "Période",
    point: (title, succeeded, failed, tokens) =>
      `${title} : ${succeeded} réussis, ${failed} échoués, ${tokens} tokens`,
  },
});
