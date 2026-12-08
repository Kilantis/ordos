import { createContext, useContext, useEffect, useState, useRef } from "react";
import type { ReactNode } from "react";
import { createPortal } from "react-dom";

// Pages supply breadcrumbs and actions without owning the application frame.

// One element of a whole trail a page supplies: a link when it has `onClick`,
// a control such as a picker with `control`, otherwise plain text. The last
// element is the page shown.
export interface TrailItem {
  key: string;
  label: ReactNode;
  onClick?: () => void;
  control?: boolean;
}

interface PageHeaderContext {
  trail: ReactNode;
  // The whole trail, in place of the section and `trail`, when a page gives one.
  items: TrailItem[] | null;
  onReturn?: () => void;
  setReturn: (callback: (() => void) | undefined) => void;
  setBreadcrumbs: (trail: ReactNode) => void;
  setItems: (items: TrailItem[] | null) => void;
}

const HeaderContext = createContext<PageHeaderContext>({
  trail: null,
  items: null,
  setReturn: () => {},
  setBreadcrumbs: () => {},
  setItems: () => {},
});

export function PageHeaderProvider({
  children,
}: {
  children: ReactNode;
}): ReactNode {
  const [trail, setBreadcrumbs] = useState<ReactNode>(null);
  const [items, setItems] = useState<TrailItem[] | null>(null);
  const [onReturn, setReturn] = useState<(() => void) | undefined>();
  return (
    <HeaderContext.Provider
      value={{
        trail,
        items,
        setItems,
        setBreadcrumbs,
        onReturn,
        setReturn: (callback) => setReturn(() => callback),
      }}
    >
      {children}
    </HeaderContext.Provider>
  );
}

export function usePageTrail(): ReactNode {
  return useContext(HeaderContext).trail;
}

export function usePageTrailItems(): TrailItem[] | null {
  return useContext(HeaderContext).items;
}

// Give the whole trail while the page is shown.
export function useTrailItems(
  items: TrailItem[],
  dependencies: unknown[],
): void {
  const { setItems } = useContext(HeaderContext);
  const latest = useRef(items);
  latest.current = items;
  useEffect(() => {
    setItems(latest.current);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, dependencies);
  useEffect(() => () => setItems(null), [setItems]);
}

export function useTrailReturn(): (() => void) | undefined {
  return useContext(HeaderContext).onReturn;
}

export function useTrail(
  trail: () => ReactNode,
  dependencies: unknown[],
  onReturn?: () => void,
): void {
  const { setBreadcrumbs, setReturn } = useContext(HeaderContext);
  const returnCallback = useRef(onReturn);
  returnCallback.current = onReturn;
  useEffect(() => {
    setBreadcrumbs(trail());
    setReturn(() => returnCallback.current?.());
    return () => {
      setBreadcrumbs(null);
      setReturn(undefined);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, dependencies);
}

const ActionsContext = createContext<HTMLElement | null | undefined>(undefined);
// The frame's action bar, which a page's own action bar does not replace.
const FrameContext = createContext<HTMLElement | null | undefined>(undefined);

export function PageActionsProvider({
  target,
  children,
}: {
  target: HTMLElement | null;
  children: ReactNode;
}) {
  return (
    <FrameContext.Provider value={target}>
      <ActionsContext.Provider value={target}>
        {children}
      </ActionsContext.Provider>
    </FrameContext.Provider>
  );
}

export function PageActions({ children }: { children: ReactNode }) {
  const target = useContext(ActionsContext);
  if (target === undefined)
    return <div className="page-actions">{children}</div>;
  return target ? createPortal(children, target) : null;
}

// Actions of a whole section, always in the frame's action bar.
export function FrameActions({ children }: { children: ReactNode }) {
  const target = useContext(FrameContext);
  if (target === undefined)
    return <div className="page-actions">{children}</div>;
  return target ? createPortal(children, target) : null;
}

const SlotContext = createContext<
  ((slot: HTMLElement | null) => void) | undefined
>(undefined);

// Page actions inside children go to the PageActionsSlot they render, or to
// the frame's action bar while no slot is shown.
export function LocalPageActions({ children }: { children: ReactNode }) {
  const frame = useContext(FrameContext);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  return (
    <SlotContext.Provider value={setSlot}>
      <ActionsContext.Provider value={slot ?? frame}>
        {children}
      </ActionsContext.Provider>
    </SlotContext.Provider>
  );
}

export function PageActionsSlot({ className }: { className?: string }) {
  const register = useContext(SlotContext);
  return <div className={className} ref={register} />;
}
