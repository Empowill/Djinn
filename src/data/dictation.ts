// What a field's dictation decides (dictation.tsx, T168): which keys start and stop it, and how a settled utterance
// joins the field's text. Pure, so the Node tests read it without a page.

// The phases of a field's dictation: idle; checking (Space asked, the status not read yet); absent (the model is not
// installed: Space downloads it); installing; listening (the microphone is open: partials, then finals); stopping
// (Stop asked: the utterance under way gets its final); failed (said for a moment, then idle).
export type DictationPhase =
  | "idle"
  | "checking"
  | "absent"
  | "installing"
  | "listening"
  | "stopping"
  | "failed";

// What a key does to a field's dictation: start it, stop it (its last final kept), cancel it (the key goes on to the
// field: what it says is not written after), or nothing.
export type DictationKey = "start" | "install" | "stop" | "cancel" | "none";

export interface KeyPress {
  key: string;
  ctrlKey?: boolean;
  altKey?: boolean;
  metaKey?: boolean;
  shiftKey?: boolean;
  isComposing?: boolean;
}

const plain = (e: KeyPress) =>
  !e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey && !e.isComposing;

const MODIFIERS = new Set(["Shift", "Control", "Alt", "Meta", "AltGraph"]);

// dictationKey is what a key does in a field whose text is value: Space in an empty field starts dictation, and only
// there (Space in a field with text, a space among them, types a space); while it runs, Space stops it (downloads the
// model when it is absent), Escape stops it, and any other key cancels it and goes on to the field. A modifier alone
// does nothing; a field that cannot dictate (no Djinn, a system without an engine) never takes Space.
export function dictationKey(
  e: KeyPress,
  value: string,
  phase: DictationPhase,
  can: boolean,
): DictationKey {
  if (e.isComposing || e.key === "Process" || MODIFIERS.has(e.key))
    return "none";
  const space = e.key === " " && plain(e);
  if (phase === "idle" || phase === "failed")
    return space && can && value === "" ? "start" : "none";
  if (space) return phase === "absent" ? "install" : "stop";
  if (e.key === "Escape") return "stop";
  return "cancel";
}

// joinFinal is the field's text with an utterance's settled text after it, a space between them unless the text ends
// with one or a new line. An empty final (noise) leaves the text as it is.
export function joinFinal(text: string, final: string): string {
  const said = final.trim();
  if (!said) return text;
  if (text === "" || /\s$/.test(text)) return text + said;
  return `${text} ${said}`;
}

// clipTo is text cut to a field's maxLength (undefined or negative: no limit), counted as the browser counts it, in
// UTF-16 units, without splitting a character in two: dictated text, written by script, is not cut by the browser.
export function clipTo(text: string, max: number | undefined): string {
  if (max === undefined || max < 0 || text.length <= max) return text;
  const end = max > 0 && /[\uD800-\uDBFF]/.test(text[max - 1]) ? max - 1 : max;
  return text.slice(0, end);
}

// partialAfter is the partial as shown after the field's text: grey, past a space when the text needs one.
export function partialAfter(text: string, partial: string): string {
  const said = partial.trim();
  if (!said) return "";
  return text === "" || /\s$/.test(text) ? said : ` ${said}`;
}

// percentOf is an install's progress, from 0 to 100, rounded down; 0 while the total is not known.
export function percentOf(done: bigint, total: bigint): number {
  if (total <= 0n) return 0;
  const p = Number((done * 100n) / total);
  return Math.max(0, Math.min(100, p));
}

// The meter of a dictation (dictation.tsx): METER_BARS bars, lit by the loudness of the microphone's sound, about ten
// times a second; METER_SPEECH is added to the lit count while the sound is speech, loud enough to be transcribed.
export const METER_BARS = 5;
export const METER_SPEECH = 8;

// levelBars is how many bars a sound lights, from its root mean square (0 to 1, full scale), in steps of 8 dB from
// -62 dB: a quiet room's noise (about -63 dB) lights none, a voice at a laptop's microphone (-46 to -37 dB) two to
// four, a loud one all five. No sound at all lights none.
export function levelBars(rms: number): number {
  if (!(rms > 0)) return 0;
  const db = 20 * Math.log10(rms);
  return Math.max(0, Math.min(METER_BARS, Math.ceil((db + 62) / 8)));
}

// meterOf is the meter's shape for a level: its lit bars, plus METER_SPEECH for speech.
export function meterOf(rms: number, speech: boolean): number {
  const bars = levelBars(rms);
  return bars + (speech && bars > 0 ? METER_SPEECH : 0);
}
