/** Keep editor shortcuts out of text controls, dialogs, and handled events. */
export function shouldIgnoreEditorShortcut(event: {
  target: EventTarget | null;
  defaultPrevented: boolean;
  isComposing?: boolean;
}): boolean {
  const target = event.target;
  return event.defaultPrevented || !!event.isComposing || (
    target instanceof HTMLElement && (
      target.isContentEditable ||
      !!target.closest('input, textarea, select, [role="combobox"], [role="listbox"], [role="slider"], [role="checkbox"], [role="switch"], [role="radio"], [role="dialog"], [role="alertdialog"]')
    )
  );
}

/** Compute an accelerated (Shift×10) or fine (Alt×0.1) numeric step clamped to [min, max]. */
export function stepNumericValue(
  current: number,
  direction: 1 | -1,
  step: number,
  modifiers: { altKey?: boolean; shiftKey?: boolean },
  min?: number,
  max?: number
): number {
  const factor = modifiers.shiftKey ? 10 : modifiers.altKey ? 0.1 : 1;
  const delta = step * factor * direction;
  const raw = current + delta;
  const precision = Math.max(0, Math.min(6, Math.ceil(-Math.log10(Math.abs(step * factor) || 1)) + 1));
  const rounded = Number(raw.toFixed(precision));
  return Math.min(max ?? Infinity, Math.max(min ?? -Infinity, rounded));
}
