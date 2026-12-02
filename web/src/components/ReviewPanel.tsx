import type { Spec } from "@json-render/core";
import { ActionProvider, Renderer, StateProvider, VisibilityProvider } from "@json-render/react";
import { useLayoutEffect, type ReactNode, type RefObject } from "react";
import { playFlip, prefersReducedMotion, type FlipOutcome, type RowSnapshots } from "../review/flip";
import { registry } from "../review/registry";

export interface PendingFlip {
  before: RowSnapshots;
  row: number | null;
  at: number;
}

type ActionHandlers = Record<string, (params: Record<string, unknown>) => Promise<unknown> | unknown>;

interface ReviewPanelProps {
  spec: Spec;
  generation: number;
  handlers: ActionHandlers;
  rootRef: RefObject<HTMLDivElement | null>;
  pendingFlip: RefObject<PendingFlip | null>;
  onFlip: (outcome: FlipOutcome | null, row: number | null) => void;
}

/** Ignore a captured layout that was never followed by a re-render. */
const FLIP_MAX_AGE_MS = 1500;

/**
 * Renders the validated review spec with json-render and plays the FLIP
 * animation after each committed change triggered by a catalog action.
 */
export function ReviewPanel({ spec, generation, handlers, rootRef, pendingFlip, onFlip }: ReviewPanelProps) {
  useLayoutEffect(() => {
    const pending = pendingFlip.current;
    if (!pending) return;
    pendingFlip.current = null;
    if (performance.now() - pending.at > FLIP_MAX_AGE_MS) return;
    onFlip(playFlip(rootRef.current, pending.before, pending.row, prefersReducedMotion()), pending.row);
  }, [spec, pendingFlip, rootRef, onFlip]);

  return (
    <div ref={rootRef} className="review-root">
      <StateProvider key={generation} initialState={spec.state}>
        <VisibilityProvider>
          <ActionProvider handlers={handlers}>
            <Renderer spec={spec} registry={registry} />
          </ActionProvider>
        </VisibilityProvider>
      </StateProvider>
    </div>
  );
}

export function ReviewPlaceholder({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="review-placeholder">
      <p className="placeholder-title">{title}</p>
      {children}
    </div>
  );
}
