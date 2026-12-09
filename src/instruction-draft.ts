// Drafts belong to the connected store, so moving between wishes, or folding the pill, never loses a word.
import { useSyncExternalStore } from "react";

import { createQueue, type PastedFile } from "./attachments";
import { type Store } from "./data/store";

export interface InstructionDraft {
  text: string;
  busy: boolean;
  error: string;
  // What became of the last text: gone to the lead, or waiting in its terminal for the developer's own line.
  notice: "" | "sent" | "waiting";
  // Files pasted into the box (Ctrl+V), dropped on it or chosen, sent with the text (LeadService.Tell files), in the
  // order they came.
  files: readonly PastedFile[];
}

const empty: InstructionDraft = {
  text: "",
  busy: false,
  error: "",
  notice: "",
  files: [],
};
const drafts = new WeakMap<
  Store,
  Map<string, ReturnType<typeof createDraft>>
>();

export function createDraft() {
  let state = empty;
  const listeners = new Set<() => void>();
  // The files being prepared to join the draft, one after the other.
  const queue = createQueue();
  return {
    get: () => state,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    set(patch: Partial<InstructionDraft>) {
      state = { ...state, ...patch };
      listeners.forEach((listener) => listener());
    },
    // type keeps a keystroke's text: no listener hears it, so typing renders nothing, unless what the pill shows
    // around the text changes (an error or a notice it clears, the send button that the first or last letter
    // enables). The snapshot is replaced all the same: a render for any other reason reads the text as typed.
    type(text: string) {
      const shown =
        state.error !== "" ||
        state.notice !== "" ||
        !state.text.trim() !== !text.trim();
      if (shown) this.set({ text, error: "", notice: "" });
      else state = { ...state, text };
    },
    // after runs work, files to prepare and join, once the work queued before it is done: one image decoded at a
    // time, and a send waits for them all (settled, that queued meanwhile too).
    after: queue.after,
    settled: queue.settled,
    // begin locks the draft and gives the text to send, trimmed; nothing while a send runs, or for a blank text
    // with no file, joined or being prepared.
    begin() {
      const text = state.text.trim();
      if (
        state.busy ||
        (!text && state.files.length === 0 && queue.preparing() === 0)
      )
        return;
      this.set({ busy: true, error: "", notice: "" });
      return text;
    },
  };
}

export function useInstructionDraft(store: Store, wishId: string) {
  let wishes = drafts.get(store);
  if (!wishes) drafts.set(store, (wishes = new Map()));
  let draft = wishes.get(wishId);
  if (!draft) wishes.set(wishId, (draft = createDraft()));
  const state = useSyncExternalStore(draft.subscribe, draft.get, draft.get);
  return { draft, state };
}
