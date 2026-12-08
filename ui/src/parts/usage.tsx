import type { UsageSummary } from "../api/api";
import { formatCosts } from "../format";
import { Note } from "./note";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./usage.css";

export function UsageDetails({ usage }: { usage?: UsageSummary }) {
  const text = useMessages(messages);
  if (!usage || (!usage.lines.length && !Object.keys(usage.counts).length)) {
    return <Note>{text.none}</Note>;
  }
  return (
    <div className="usage-details">
      <dl className="usage-totals">
        <dt>{text.cost}</dt>
        <dd>{formatCosts(usage.costs)}</dd>
        <dt>{text.tokens}</dt>
        <dd>{usage.tokens}</dd>
        {usage.unpricedTokens !== "0" && (
          <>
            <dt>{text.unpriced}</dt>
            <dd>{usage.unpricedTokens}</dd>
          </>
        )}
      </dl>
      {usage.lines.length > 0 && (
        <ul className="usage-lines" aria-label={text.models}>
          {usage.lines.map((line, index) => (
            <li key={`${line.model}:${line.category}:${index}`}>
              <div>
                <strong>{line.model}</strong>
                <span>{line.category}</span>
              </div>
              <div>
                <span>{text.quantity(line.quantity)}</span>
                <span>
                  {line.cost === undefined
                    ? text.notPriced
                    : `${line.cost} ${line.currency ?? ""}`}
                </span>
                {line.pricePerMillion !== undefined && (
                  <small>
                    {text.perMillion(line.pricePerMillion, line.currency ?? "")}
                  </small>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {Object.keys(usage.counts).length > 0 && (
        <section aria-label={text.measurements}>
          <h3>{text.measurements}</h3>
          <dl className="usage-totals">
            {Object.entries(usage.counts).map(([name, value]) => (
              <div key={name}>
                <dt>{name}</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
        </section>
      )}
    </div>
  );
}

const messages = defineMessages({
  en: {
    none: "No usage reported.",
    cost: "Cost",
    tokens: "Tokens",
    unpriced: "Unpriced tokens",
    models: "Model usage",
    quantity: (quantity: string) => `${quantity} tokens`,
    notPriced: "Not priced",
    perMillion: (price: string, currency: string) =>
      `${price} ${currency} / 1M tokens`,
    measurements: "Measurements",
  },
  fr: {
    none: "Aucune consommation signalée.",
    cost: "Coût",
    tokens: "Tokens",
    unpriced: "Tokens non tarifés",
    models: "Consommation par modèle",
    quantity: (quantity) => `${quantity} tokens`,
    notPriced: "Non tarifé",
    perMillion: (price, currency) => `${price} ${currency} / 1 M tokens`,
    measurements: "Mesures",
  },
});
