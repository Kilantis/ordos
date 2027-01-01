import { Menu } from "../../../design-system/src/components/Menu";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close, Plus } from "../../../design-system/src/components/icons";
import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { models, saveModel, deleteModel } from "../api/models";
import type { ListedModelPrice } from "../api/models";
import { errorMessage } from "../api/errors";
import {
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { PageActions } from "../shell/actions";
import { ModeSwitch } from "../parts/mode-switch";
import { ConfigurationSource } from "./configuration-source";
import { useConfigurationEditor } from "./configuration-editor";
import { Drawer } from "../parts/drawer";
import { Choice, Text } from "../parts/field";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import "./model-prices.css";

type Action =
  | { type: "edit"; price?: ListedModelPrice }
  | { type: "delete"; price: ListedModelPrice };

export function ModelPrices() {
  const can = useAllowed();
  const canWrite = can("put-model");
  const canDelete = can("delete-model");
  const client = useQueryClient();
  const text = useMessages(messages);
  const position = usePageCursor("model-prices");
  const answer = useApiQuery(
    ["model-prices", position.cursor, position.limit],
    () => models(position.cursor, position.limit),
    () => false,
    !can("list-models"),
  );
  const categories = answer?.ok
    ? [
        ...new Set(
          answer.value.items.flatMap((price) => Object.keys(price.prices)),
        ),
      ].sort((a, b) => {
        const common = ["input", "output", "cached-input", "cache-write"];
        const rank = (value: string) =>
          common.includes(value) ? common.indexOf(value) : common.length;
        return rank(a) - rank(b) || a.localeCompare(b);
      })
    : [];
  const [action, setAction] = useState<Action>();
  const [notice, setNotice] = useState("");
  const { yaml, showYaml, editStateChanged, guard } = useConfigurationEditor();
  function saved(message: string) {
    setAction(undefined);
    setNotice(message);
    void client.invalidateQueries({ queryKey: ["model-prices"] });
  }
  // Refresh the list so reopening the editor loads the current version.
  function refused() {
    void client.invalidateQueries({ queryKey: ["model-prices"] });
  }
  if (yaml && can("list-models"))
    return (
      <>
        {guard}
        <PageActions>
          <ModeSwitch yaml show={showYaml} />
        </PageActions>
        <ConfigurationSource
          onEditStateChange={editStateChanged}
          subject="prices"
          editable={canWrite === true}
          applied={() =>
            void client.invalidateQueries({ queryKey: ["model-prices"] })
          }
        />
      </>
    );
  return (
    <section className="model-prices" aria-label={text.modelPrices}>
      {guard}
      {can("list-models") && (
        <PageActions>
          {canWrite && (
            <Button variant="quiet" onClick={() => setAction({ type: "edit" })}>
              <Plus size={16} /> {text.add}
            </Button>
          )}
          <ModeSwitch yaml={false} show={showYaml} />
        </PageActions>
      )}
      <p className="model-prices-intro">{text.intro}</p>
      {notice && <p role="status">{notice}</p>}
      {can("list-models") === undefined ? (
        <Note>{text.loadingPermissions}</Note>
      ) : !can("list-models") ? (
        <Note>{text.noPermission}</Note>
      ) : !answer ? (
        <Note>{text.loading}</Note>
      ) : !answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : (
        <>
          {answer.value.items.length === 0 ? (
            <Note>{text.empty}</Note>
          ) : (
            <div className="model-prices-table">
              <table aria-label={text.modelPrices}>
                <thead>
                  <tr>
                    <th scope="col">{text.model}</th>
                    <th scope="col">{text.currency}</th>
                    {categories.map((category) => (
                      <th scope="col" key={category}>
                        {category.replaceAll("-", " ")}
                      </th>
                    ))}
                    {(canWrite || canDelete) && (
                      <th scope="col">{text.actions}</th>
                    )}
                  </tr>
                </thead>
                <tbody>
                  {answer.value.items.map((price) => (
                    <tr key={price.model}>
                      <th scope="row">{price.model}</th>
                      <td data-label={text.currency}>{price.currency}</td>
                      {categories.map((category) => (
                        <td
                          key={category}
                          className="model-prices-value"
                          data-label={category.replaceAll("-", " ")}
                        >
                          {!Object.hasOwn(price.prices, category)
                            ? "—"
                            : Number(price.prices[category]).toLocaleString(
                                currentLocale(),
                                { maximumFractionDigits: 6 },
                              )}
                        </td>
                      ))}
                      {(canWrite || canDelete) && (
                        <td className="model-prices-menu">
                          <Menu
                            label={text.actionsFor(price.model)}
                            items={[
                              ...(canWrite
                                ? [
                                    {
                                      key: "edit",
                                      label: text.edit,
                                      onSelect: () =>
                                        setAction({ type: "edit", price }),
                                    },
                                  ]
                                : []),
                              ...(canDelete
                                ? [
                                    {
                                      key: "delete",
                                      label: text.delete,
                                      danger: true,
                                      onSelect: () =>
                                        setAction({ type: "delete", price }),
                                    },
                                  ]
                                : []),
                            ]}
                          />
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <Pagination
            position={position}
            next={answer.value.next}
            rowCount={answer.value.items.length}
          />
        </>
      )}
      {action &&
        (action.type === "edit" ? canWrite : canDelete) &&
        (action.type === "edit" ? (
          <PriceEditor
            key={action.price?.model ?? "new"}
            price={action.price}
            onClose={() => setAction(undefined)}
            onSave={() => saved(text.saved)}
            onRefused={refused}
          />
        ) : (
          <DeletePrice
            price={action.price}
            onClose={() => setAction(undefined)}
            onSave={() => saved(text.deleted)}
            onRefused={refused}
          />
        ))}
    </section>
  );
}

function PriceEditor({
  price,
  onClose,
  onSave,
  onRefused,
}: {
  price?: ListedModelPrice;
  onClose: () => void;
  onSave: () => void;
  onRefused: () => void;
}) {
  const frame = useRef<HTMLDialogElement>(null);
  const text = useMessages(messages);
  const [model, setModel] = useState(price?.model ?? "");
  const [currency, setCurrency] = useState(price?.currency ?? "USD");
  const initialRows = Object.entries({
    input: "",
    output: "",
    "cached-input": "",
    "cache-write": "",
    ...price?.prices,
  });
  const [rows, setRows] = useState(initialRows);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const dirty =
    model !== (price?.model ?? "") ||
    currency !== (price?.currency ?? "USD") ||
    JSON.stringify(rows) !== JSON.stringify(initialRows);
  async function submit() {
    setError("");
    const bytes = (value: string) => new TextEncoder().encode(value).length;
    if (!model || model.trim() !== model || bytes(model) > 120)
      return setError(text.modelName);
    if (!/^[A-Z]{3}$/.test(currency)) return setError(text.currencyCode);
    const pricedRows = rows.filter(([, rate]) => rate !== "");
    if (!pricedRows.length) return setError(text.oneRate);
    if (pricedRows.length > 32) return setError(text.maxCategories);
    if (
      pricedRows.some(
        ([category]) =>
          !category || category.trim() !== category || bytes(category) > 64,
      )
    )
      return setError(text.categoryName);
    if (
      new Set(pricedRows.map(([category]) => category)).size !==
      pricedRows.length
    )
      return setError(text.uniqueCategory);
    if (
      pricedRows.some(
        ([, rate]) => !/^(0|[1-9][0-9]{0,8})(\.[0-9]{1,6})?$/.test(rate!),
      )
    )
      return setError(text.rateFormat);
    setBusy(true);
    try {
      const result = await saveModel(
        {
          model,
          currency,
          prices: Object.fromEntries(pricedRows),
        },
        price,
      );
      if (!result.ok) {
        setError(
          result.error.code === "ALREADY_EXISTS"
            ? text.exists
            : errorMessage(result.error),
        );
        onRefused();
      } else onSave();
    } finally {
      setBusy(false);
    }
  }
  return (
    <Drawer
      frame={frame}
      title={price ? text.editTitle : text.add}
      busy={busy}
      dirty={dirty}
      onClose={onClose}
    >
      <form
        className="model-price-form"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <fieldset disabled={busy}>
          {price ? (
            <div>
              <span>{text.model}</span>
              <p className="model-price-name">{model}</p>
            </div>
          ) : (
            <Text
              label={text.model}
              value={model}
              set={setModel}
              focus
              hint={text.modelHint}
            />
          )}
          <Choice
            label={text.currency}
            value={currency}
            set={setCurrency}
            options={[
              ...new Set([
                "USD",
                "EUR",
                "GBP",
                currency,
                ...Intl.supportedValuesOf("currency"),
              ]),
            ]}
          />
          <p className="model-price-help">{text.help}</p>
          {rows.map(([category, rate], index) => (
            <div className="model-price-row" key={index}>
              <Text
                label={text.category(index + 1)}
                value={category!}
                set={(value) =>
                  setRows(
                    rows.map((row, i) =>
                      i === index ? [value, row[1]!] : row,
                    ),
                  )
                }
              />
              <Text
                label={text.rate(index + 1)}
                value={rate!}
                inputMode="decimal"
                set={(value) =>
                  setRows(
                    rows.map((row, i) =>
                      i === index ? [row[0]!, value] : row,
                    ),
                  )
                }
              />
              <IconButton
                label={text.removeCategory(index + 1)}
                onClick={() => setRows(rows.filter((_, i) => i !== index))}
              >
                <Close size={16} />
              </IconButton>
            </div>
          ))}
          <Button
            disabled={rows.length >= 32}
            onClick={() => setRows([...rows, ["", ""]])}
          >
            {text.addCategory}
          </Button>
        </fieldset>
        {error && <p role="alert">{error}</p>}
        {price && <p>{text.replaces}</p>}
        <Button type="submit" variant="primary" disabled={busy}>
          {busy ? text.saving : text.save}
        </Button>
      </form>
    </Drawer>
  );
}

function DeletePrice({
  price,
  onClose,
  onSave,
  onRefused,
}: {
  price: ListedModelPrice;
  onClose: () => void;
  onSave: () => void;
  onRefused: () => void;
}) {
  const frame = useRef<HTMLDialogElement>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const text = useMessages(messages);
  return (
    <Drawer
      frame={frame}
      title={text.deleteTitle}
      busy={busy}
      onClose={onClose}
    >
      <div className="model-price-form">
        <p>{text.deleteConfirm(price.model)}</p>
        {error && <p role="alert">{error}</p>}
        <Button
          variant="danger"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            setError("");
            try {
              const result = await deleteModel(price);
              if (result.ok) onSave();
              else {
                setError(errorMessage(result.error));
                onRefused();
              }
            } finally {
              setBusy(false);
            }
          }}
        >
          {busy ? text.deleting : text.deleteTitle}
        </Button>
      </div>
    </Drawer>
  );
}

const messages = defineMessages({
  en: {
    modelPrices: "Model prices",
    add: "Add model price",
    intro: "Rates per million tokens.",
    loadingPermissions: "Loading permissions…",
    noPermission: "You do not have permission to read model prices.",
    loading: "Loading model prices…",
    empty:
      "No model prices on this page. Models without rates remain unpriced.",
    model: "Model",
    currency: "Currency",
    actions: "Actions",
    actionsFor: (model: string) => `Actions for ${model}`,
    edit: "Edit",
    delete: "Delete",
    saved: "Model price saved.",
    deleted: "Model price deleted. Recorded costs are unchanged.",
    modelName: "Enter a model name of 1–120 bytes without surrounding spaces.",
    currencyCode: "Currency must be three uppercase letters, such as USD.",
    oneRate: "Enter at least one rate.",
    maxCategories: "Use at most 32 categories.",
    categoryName:
      "Category names must contain 1–64 bytes without surrounding spaces.",
    uniqueCategory: "Each category must have a unique name.",
    rateFormat:
      "Rates must be nonnegative decimals with at most nine integer and six fractional digits.",
    exists:
      "This model already has rates. Choose Edit to replace them.",
    editTitle: "Edit model price",
    modelHint: "Use the exact model name reported by the provider.",
    help: "Per million tokens. Leave blank if unpriced. Enter 0 for free usage.",
    category: (number: number) => `Category ${number}`,
    rate: (number: number) => `Rate ${number}`,
    removeCategory: (number: number) => `Remove category ${number}`,
    addCategory: "Add category",
    replaces: "Replaces current rates. Historical costs stay unchanged.",
    saving: "Saving…",
    save: "Save model price",
    deleteTitle: "Delete model price",
    deleteConfirm: (model: string) => (
      <>
        Remove current rates for <strong>{model}</strong>? Future usage will be
        unpriced until rates are added again. Recorded costs are unchanged.
      </>
    ),
    deleting: "Deleting…",
  },
  fr: {
    modelPrices: "Prix des modèles",
    add: "Ajouter un prix de modèle",
    intro: "Tarifs par million de tokens.",
    loadingPermissions: "Chargement des permissions…",
    noPermission: "Vous n'avez pas la permission de lire les prix des modèles.",
    loading: "Chargement des prix des modèles…",
    empty:
      "Aucun tarif de modèle sur cette page. Le coût des modèles sans tarif ne peut pas être calculé.",
    model: "Modèle",
    currency: "Devise",
    actions: "Actions",
    actionsFor: (model) => `Actions pour ${model}`,
    edit: "Modifier",
    delete: "Supprimer",
    saved: "Prix du modèle enregistré.",
    deleted: "Prix du modèle supprimé. Les coûts enregistrés sont inchangés.",
    modelName:
      "Saisissez un nom de modèle de 1 à 120 octets sans espaces autour.",
    currencyCode:
      "La devise doit comporter trois lettres majuscules, par exemple USD.",
    oneRate: "Saisissez au moins un tarif.",
    maxCategories: "Utilisez au plus 32 catégories.",
    categoryName:
      "Les noms de catégorie doivent comporter de 1 à 64 octets sans espaces autour.",
    uniqueCategory: "Chaque catégorie doit avoir un nom unique.",
    rateFormat:
      "Les tarifs doivent être des décimaux positifs ou nuls avec au plus neuf chiffres entiers et six décimales.",
    exists:
      "Ce modèle a déjà des tarifs. Ouvrez son action Modifier pour les remplacer.",
    editTitle: "Modifier le prix du modèle",
    modelHint: "Utilisez le nom exact du modèle indiqué par le fournisseur.",
    help: "Par million de tokens. Laissez vide si le tarif est inconnu ; 0 signifie gratuit.",
    category: (number) => `Catégorie ${number}`,
    rate: (number) => `Tarif ${number}`,
    removeCategory: (number) => `Retirer la catégorie ${number}`,
    addCategory: "Ajouter une catégorie",
    replaces:
      "Remplace les tarifs actuels. Les coûts historiques restent inchangés.",
    saving: "Enregistrement…",
    save: "Enregistrer le prix du modèle",
    deleteTitle: "Supprimer le prix du modèle",
    deleteConfirm: (model) => (
      <>
        Retirer les tarifs actuels de <strong>{model}</strong> ? Le coût de la
        consommation future ne pourra pas être calculé jusqu'à l'ajout de
        nouveaux tarifs. Les coûts enregistrés sont inchangés.
      </>
    ),
    deleting: "Suppression…",
  },
});
