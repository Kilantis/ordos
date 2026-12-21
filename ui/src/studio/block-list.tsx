// The blocks of a job, in order: each one sums up what it does and opens its
// form; blocks move by dragging their handle or with the arrow buttons.
import {
  DndContext,
  KeyboardSensor,
  PointerSensor,
  closestCenter,
  useSensor,
  useSensors,
} from "@dnd-kit/core";
import type { DragEndEvent } from "@dnd-kit/core";
import {
  SortableContext,
  arrayMove,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
} from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { useContext, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Menu } from "../../../design-system/src/components/Menu";
import {
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Close,
  Plus,
} from "../../../design-system/src/components/icons";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { ReadOnlyContext } from "../parts/read-only";
import {
  BlockForm,
  blockKinds,
  blockSummary,
  blockTitle,
  useBlockText,
} from "./block-forms";
import type { AgentSetting, ResultSetting } from "./block-forms";
import { emptyBlock } from "./model/blocks";
import type { Block, BlockKind, JobBlock } from "./model/blocks";

export function BlockList({
  blocks,
  set,
  agent,
  result,
  warnings,
}: {
  blocks: JobBlock[];
  set: (blocks: JobBlock[]) => void;
  agent: AgentSetting;
  result: ResultSetting;
  // Notes about a block, by its ID, such as missing access.
  warnings: Record<string, ReactNode[]>;
}): ReactElement {
  const text = useMessages(messages);
  const kinds = useBlockText();
  const readOnly = useContext(ReadOnlyContext);
  // The blocks whose form is open; a new block opens.
  const [open, setOpen] = useState<Set<string>>(() => new Set());
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, {
      coordinateGetter: sortableKeyboardCoordinates,
    }),
  );
  const toggle = (id: string) =>
    setOpen((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  function add(kind: BlockKind): void {
    const id = crypto.randomUUID();
    set([...blocks, { id, block: emptyBlock(kind) }]);
    setOpen((current) => new Set(current).add(id));
  }
  function move(from: number, to: number): void {
    if (to < 0 || to >= blocks.length) return;
    set(arrayMove(blocks, from, to));
  }
  function moved(event: DragEndEvent): void {
    const { active, over } = event;
    if (!over || active.id === over.id) return;
    move(
      blocks.findIndex((one) => one.id === active.id),
      blocks.findIndex((one) => one.id === over.id),
    );
  }
  return (
    <div className="studio-blocks">
      {blocks.length === 0 && <p className="studio-empty">{text.noBlock}</p>}
      <DndContext
        sensors={sensors}
        collisionDetection={closestCenter}
        onDragEnd={moved}
      >
        <SortableContext
          items={blocks.map((one) => one.id)}
          strategy={verticalListSortingStrategy}
        >
          <ol className="studio-blocks__list" aria-label={text.blocks}>
            {blocks.map(({ id, block }, at) => (
              <BlockCard
                key={id}
                id={id}
                number={at + 1}
                title={blockTitle(kinds, block.kind)}
                summary={blockSummary(kinds, block)}
                kind={block.kind}
                open={open.has(id)}
                toggle={() => toggle(id)}
                warnings={warnings[id] ?? []}
                movable={!readOnly}
                up={at > 0 ? () => move(at, at - 1) : undefined}
                down={at < blocks.length - 1 ? () => move(at, at + 1) : undefined}
                remove={
                  readOnly
                    ? undefined
                    : () => set(blocks.filter((one) => one.id !== id))
                }
              >
                <fieldset className="studio-block__form" disabled={readOnly}>
                  <BlockForm
                    block={block}
                    set={(next: Block) =>
                      set(
                        blocks.map((one) =>
                          one.id === id ? { id, block: next } : one,
                        ),
                      )
                    }
                    agent={agent}
                    result={result}
                  />
                </fieldset>
              </BlockCard>
            ))}
          </ol>
        </SortableContext>
      </DndContext>
      {!readOnly && (
        <Menu
          label={text.add}
          align="start"
          className="studio-blocks__add"
          items={blockKinds.map((kind) => ({
            key: kind,
            label: `${blockTitle(kinds, kind)} — ${kinds.description(kind)}`,
            onSelect: () => add(kind),
          }))}
          renderTrigger={(props) => (
            <Button {...props} variant="outline" icon={<Plus size={16} />}>
              {text.add}
            </Button>
          )}
        />
      )}
    </div>
  );
}

function BlockCard({
  id,
  number,
  title,
  summary,
  kind,
  open,
  toggle,
  warnings,
  movable,
  up,
  down,
  remove,
  children,
}: {
  id: string;
  number: number;
  title: string;
  summary: string;
  kind: BlockKind;
  open: boolean;
  toggle: () => void;
  warnings: ReactNode[];
  movable: boolean;
  up?: () => void;
  down?: () => void;
  remove?: () => void;
  children: ReactNode;
}): ReactElement {
  const text = useMessages(messages);
  const {
    attributes,
    listeners,
    setNodeRef,
    setActivatorNodeRef,
    transform,
    transition,
    isDragging,
  } = useSortable({ id, disabled: !movable });
  return (
    <li
      ref={setNodeRef}
      className={`studio-block studio-block--${kind}`}
      data-dragging={isDragging || undefined}
      style={{ transform: CSS.Transform.toString(transform), transition }}
    >
      <div className="studio-block__head">
        {movable && (
          <button
            ref={setActivatorNodeRef}
            type="button"
            className="studio-block__handle"
            aria-label={text.drag(number)}
            title={text.drag(number)}
            {...attributes}
            {...listeners}
          >
            ⋮⋮
          </button>
        )}
        <button
          type="button"
          className="studio-block__toggle"
          aria-expanded={open}
          onClick={toggle}
        >
          <span className="studio-block__number">{number}</span>
          <span className="studio-block__chevron" aria-hidden="true">
            {open ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
          </span>
          <span className="studio-block__title">{title}</span>
          <span className="studio-block__summary">{summary}</span>
        </button>
        {movable && (
          <span className="studio-block__actions">
            <IconButton label={text.up(number)} disabled={!up} onClick={up}>
              <ChevronUp size={16} />
            </IconButton>
            <IconButton label={text.down(number)} disabled={!down} onClick={down}>
              <ChevronDown size={16} />
            </IconButton>
            {remove && (
              <IconButton label={text.remove(number)} tone="danger" onClick={remove}>
                <Close size={16} />
              </IconButton>
            )}
          </span>
        )}
      </div>
      {warnings.length > 0 && (
        <ul className="studio-block__warnings">
          {warnings.map((warning, at) => (
            <li key={at}>{warning}</li>
          ))}
        </ul>
      )}
      {open && <div className="studio-block__body">{children}</div>}
    </li>
  );
}

const messages = defineMessages({
  en: {
    blocks: "What the job does",
    noBlock: "This job does nothing yet. Add what it must do, in order.",
    add: "Add a block",
    drag: (n: number) => `Move block ${n}`,
    up: (n: number) => `Move block ${n} up`,
    down: (n: number) => `Move block ${n} down`,
    remove: (n: number) => `Remove block ${n}`,
  },
  fr: {
    blocks: "Ce que fait le job",
    noBlock:
      "Ce job ne fait encore rien. Ajoutez ce qu'il doit faire, dans l'ordre.",
    add: "Ajouter un bloc",
    drag: (n) => `Déplacer le bloc ${n}`,
    up: (n) => `Monter le bloc ${n}`,
    down: (n) => `Descendre le bloc ${n}`,
    remove: (n) => `Retirer le bloc ${n}`,
  },
});
