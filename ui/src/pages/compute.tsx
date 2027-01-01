import "./job-access.css";
import { Text } from "../parts/field";
import {
  computeAmounts,
  computeKinds,
  type ComputeResources,
} from "../api/compute";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

const labels = {
  requests: {
    cpu: "cpuRequest",
    memory: "memoryRequest",
    disk: "diskRequest",
  },
  limits: { cpu: "cpuLimit", memory: "memoryLimit", disk: "diskLimit" },
} as const;

// Each amount is edited on its own: an empty field inherits the enclosing
// value, then the project default.
export function ComputeEditor({
  value,
  inherited,
  change,
}: {
  value?: ComputeResources;
  inherited?: ComputeResources;
  change: (value: ComputeResources) => void;
}) {
  const text = useMessages(messages);
  return (
    <fieldset className="job-access-resource">
      <legend>{text.compute}</legend>
      <small>{text.hint}</small>
      <div className="compute-amounts">
        {computeAmounts.map((amount) =>
          computeKinds.map((kind) => (
            <Text
              key={`${kind}.${amount}`}
              label={text[labels[kind][amount]]}
              width="short"
              value={value?.[kind]?.[amount] ?? ""}
              placeholder={inherited?.[kind]?.[amount] ?? ""}
              set={(text) =>
                change({
                  ...value,
                  [kind]: { ...value?.[kind], [amount]: text },
                })
              }
            />
          )),
        )}
      </div>
    </fieldset>
  );
}

const messages = defineMessages({
  en: {
    compute: "Compute",
    hint: "Enter CPU in cores (500m or 2) and memory or disk space in units such as 512Mi or 4Gi. Blank fields inherit the parent value or fall back to the project default. Docker applies only the CPU limit, memory limit and memory request.",
    cpuRequest: "CPU request",
    memoryRequest: "Memory request",
    diskRequest: "Disk request",
    cpuLimit: "CPU limit",
    memoryLimit: "Memory limit",
    diskLimit: "Disk limit",
  },
  fr: {
    compute: "Calcul",
    hint: "CPU en cœurs, par exemple 500m ou 2 ; mémoire et disque par exemple 512Mi ou 4Gi. Une quantité vide est héritée, sinon la valeur par défaut d'ordos s'applique. Docker n'applique que la limite CPU, la limite mémoire et la demande mémoire.",
    cpuRequest: "Demande CPU",
    memoryRequest: "Demande mémoire",
    diskRequest: "Demande disque",
    cpuLimit: "Limite CPU",
    memoryLimit: "Limite mémoire",
    diskLimit: "Limite disque",
  },
});
