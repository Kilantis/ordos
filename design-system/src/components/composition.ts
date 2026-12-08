import type { KeyboardEvent } from "react";

/** Reports a key press that belongs to an IME composition. Safari sends the
 * Enter that commits a composition with isComposing false and keyCode 229. */
export function isComposing(event: KeyboardEvent): boolean {
  return event.nativeEvent.isComposing || event.keyCode === 229;
}
