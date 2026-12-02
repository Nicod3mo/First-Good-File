/**
 * FLIP (First, Last, Invert, Play) for review rows, keyed by spreadsheet row
 * number via `data-row`. `captureRows` runs before a state change; `playFlip`
 * runs in a layout effect after React has committed the new layout and
 * animates each row from where it was to where it is now with the Web
 * Animations API. With `prefers-reduced-motion: reduce` nothing moves; the
 * edited row only gets a brief highlight.
 */

export interface RowSnapshot {
  rect: DOMRect;
  disposition: string | undefined;
}

export type RowSnapshots = Map<string, RowSnapshot>;

export interface FlipOutcome {
  row: string;
  from: string | undefined;
  to: string | undefined;
  element: HTMLElement;
}

const MOVE_EASING = "cubic-bezier(0.2, 0.8, 0.2, 1)";

export function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

function rows(root: ParentNode): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>("[data-row]"));
}

export function captureRows(root: ParentNode | null): RowSnapshots {
  const snapshots: RowSnapshots = new Map();
  if (!root) return snapshots;
  for (const element of rows(root)) {
    const key = element.dataset.row;
    if (!key) continue;
    snapshots.set(key, {
      rect: element.getBoundingClientRect(),
      disposition: element.dataset.disposition,
    });
  }
  return snapshots;
}

function canAnimate(element: HTMLElement): boolean {
  return typeof element.animate === "function";
}

function highlight(element: HTMLElement, accepted: boolean): void {
  if (!canAnimate(element)) return;
  const color = accepted ? "rgba(61, 220, 151, 0.55)" : "rgba(255, 107, 129, 0.55)";
  element.animate(
    [
      { boxShadow: `0 0 0 2px ${color}, 0 0 28px ${color}` },
      { boxShadow: "0 0 0 0 rgba(0, 0, 0, 0)" },
    ],
    { duration: 1400, easing: "ease-out" },
  );
}

/**
 * Animates rows from their captured positions to their current ones and
 * returns what happened to `focusRow` (if it is still rendered).
 */
export function playFlip(
  root: ParentNode | null,
  before: RowSnapshots,
  focusRow: number | null,
  reducedMotion: boolean,
): FlipOutcome | null {
  if (!root) return null;
  const focusKey = focusRow === null ? null : String(focusRow);
  let outcome: FlipOutcome | null = null;

  for (const element of rows(root)) {
    const key = element.dataset.row;
    if (!key) continue;
    const previous = before.get(key);
    const isFocus = key === focusKey;
    if (isFocus) {
      outcome = {
        row: key,
        from: previous?.disposition,
        to: element.dataset.disposition,
        element,
      };
    }
    if (!previous || !canAnimate(element)) continue;

    const accepted = element.dataset.disposition === "accepted";
    if (reducedMotion) {
      if (isFocus) highlight(element, accepted);
      continue;
    }

    const now = element.getBoundingClientRect();
    const dx = previous.rect.left - now.left;
    const dy = previous.rect.top - now.top;
    const moved = Math.abs(dx) >= 1 || Math.abs(dy) >= 1;

    if (moved) {
      element.animate(
        isFocus
          ? [
              { transform: `translate(${dx}px, ${dy}px) scale(1)`, zIndex: 2 },
              { transform: `translate(${dx * 0.45}px, ${dy * 0.45}px) scale(1.025)`, zIndex: 2, offset: 0.45 },
              { transform: "translate(0, 0) scale(1)", zIndex: 2 },
            ]
          : [{ transform: `translate(${dx}px, ${dy}px)` }, { transform: "translate(0, 0)" }],
        { duration: isFocus ? 700 : 420, easing: MOVE_EASING },
      );
    }
    if (isFocus) highlight(element, accepted);
  }
  return outcome;
}
