// Dictation in the window's free-text fields (T168): Space in an empty field opens the microphone of djinn up
// (DictationService, internal/dictation); the words come grey as they are heard, in a copy of the field laid over it,
// and are written into the field, white, once settled. Space again, Escape or a click stops it, the utterance under
// way kept (a click, which may send the field, writes the grey words first: their final replaces them while the field
// still holds them); any other key cancels it and goes on to the field. One field dictates at a time. The Djinn's eye holds a
// microphone by the field (djinn-eye.tsx) while it listens, and a meter on the field's top right shows the sound the
// microphone hears, about ten times a second: its bars light with the voice, in the flame's saffron while it is speech,
// and stay dark when no sound comes.
//
// The words go in at the cursor, the text around them untouched, in place of the text selected if any: Space starts only
// in an empty field, but the microphone button (DictateButton), left of the paper clip, starts in a field that holds
// text too, and stops; it keeps the field's focus and cursor.
//
// Every TextField and TextLine dictates (text-field.tsx): their owners hear the settled text as typed text. A model
// not installed yet is offered for download first (Space or the button downloads it, about 700 MB, once); a system
// without a speech engine never takes Space, and the button says so. An empty field that gets the focus has djinn up load the speech model ahead (Prepare):
// loading it takes some seconds, which the first words of the first dictation after a while waited for (W1946). Until
// it is loaded, the field says so and the eye's microphone stays unlit.
import {
  type CSSProperties,
  type RefObject,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { Mic } from "lucide-react";
import { createPortal } from "react-dom";

import { DictationEventKind } from "../gen/ts/dictation/v1/dictation_pb";
import { type Clients, message } from "./data/client";
import {
  type DictationPhase,
  type KeyPress,
  METER_BARS,
  METER_SPEECH,
  type Spot,
  dictationKey,
  insertSaid,
  meterOf,
  percentOf,
  spotText,
} from "./data/dictation";
import { useDjinn } from "./data/djinn";
import { DICTATION_PERCH } from "./data/eye";
import { EyePerch, eyeDictating } from "./djinn-eye";
import { t } from "./i18n";
import { TooltipButton } from "./tooltip";
import "./dictation.css";

type Client = Clients["dictation"];
type Field = HTMLTextAreaElement | HTMLInputElement;

// What a field shows of its dictation: its phase, the partial heard (grey), a note under the field (the model to
// download, its progress, a failure), whether the speech engine is loaded (until then, the field says the model
// loads), and where its words go.
export interface DictationView {
  phase: DictationPhase;
  partial: string;
  note: string;
  ready: boolean;
  spot: Spot;
}

const atEnd = (text: string): Spot => ({ before: text, picked: "", after: "" });

const IDLE: DictationView = {
  phase: "idle",
  partial: "",
  note: "",
  ready: false,
  spot: atEnd(""),
};

// How long a failure stays said under the field, and how long a stopped dictation may take to send its last final:
// on a busy machine, the engine may take seconds to settle the utterance under way. The stream ends right after it;
// the limit only frees a field whose stream never ends (3 s cut the final being computed, and no text came: W1932).
const FAILED_MS = 4_000;
const STOP_MS = 15_000;

// A system without a speech engine, learned once: Space types a space again.
let unsupported = false;
// The download of the model, shared by the fields that wait for it, and the fields that show its progress.
let installing: Promise<void> | undefined;
const progressListeners = new Set<(percent: number) => void>();
// The field that dictates: a Space in another one ends it.
const dictating: { field?: FieldDictation } = {};
// When the page last asked djinn up to load the model ahead (prepare), and how long until it asks again: djinn up keeps
// it loaded five minutes from each ask, a focus does not need to ask at each field.
let preparedAt = -Infinity;
const PREPARE_MS = 30_000;
// Each field's dictation, for the button beside it, and the buttons that follow the phases.
const dictations = new WeakMap<Field, FieldDictation>();
const phaseListeners = new Set<() => void>();
const subscribePhases = (listener: () => void) => {
  phaseListeners.add(listener);
  return () => {
    phaseListeners.delete(listener);
  };
};
// What marks a microphone button: a click on it does not stop the dictation before the button does.
const BUTTON = "data-dictate";

// resetDictation forgets what the page learned of dictation, for the tests.
export function resetDictation() {
  unsupported = false;
  installing = undefined;
  preparedAt = -Infinity;
  progressListeners.clear();
  dictating.field?.cancel();
  dictating.field = undefined;
}

export interface DictationEnv {
  client: () => Client | undefined;
  field: () => Field | null;
  // Writes the field's whole text, as if typed: its owner hears it. The selection goes from start to end.
  write: (text: string, start: number, end: number) => void;
  // The most characters the field takes; undefined or negative, no limit.
  limit: () => number | undefined;
  show: (view: DictationView) => void;
}

// FieldDictation is one field's dictation, out of React: the hook keeps one per field.
export class FieldDictation {
  view: DictationView = IDLE;
  // Bumped by each start and each end: a stream or a status that answers late, for an older dictation, is dropped.
  private gen = 0;
  // Whether finals are written: false once cancelled by another key.
  private keep = true;
  private abort?: AbortController;
  private timer?: ReturnType<typeof setTimeout>;
  private noteTimer?: ReturnType<typeof setTimeout>;
  private stopProgress?: () => void;
  // The utterance the partial shown belongs to.
  private heard = -1;
  // The partial written into the field by a click (settle), and the spot it was written at: its final replaces it only
  // while the field still holds it.
  private settled?: { utterance: number; from: Spot };
  // Whether the field had the focus once: before, its cursor is nobody's choice.
  private focused = false;
  // The meter's shape (meterOf), kept out of the view: ten levels a second render the meter alone, not the ghost.
  private meterShape = 0;
  private readonly meterListeners = new Set<() => void>();

  constructor(
    readonly id: string,
    private readonly env: DictationEnv,
  ) {}

  get phase() {
    return this.view.phase;
  }

  // subscribeMeter and meter are the meter's store, for useSyncExternalStore.
  subscribeMeter = (listener: () => void) => {
    this.meterListeners.add(listener);
    return () => {
      this.meterListeners.delete(listener);
    };
  };
  meter = () => this.meterShape;

  private hear(shape: number) {
    if (shape === this.meterShape) return;
    this.meterShape = shape;
    for (const listener of this.meterListeners) listener();
  }

  private set(next: Partial<DictationView>) {
    const phase = this.view.phase;
    this.view = { ...this.view, ...next };
    this.env.show(this.view);
    if (this.view.phase !== phase)
      for (const listener of phaseListeners) listener();
  }

  // toggle is the button's click: what Space does while a dictation runs, and its start in any field, with text or
  // not. The field keeps the focus and its cursor, or takes them back; one never focused dictates at its end.
  toggle() {
    if (this.phase === "absent") {
      this.install();
      return;
    }
    if (this.phase !== "idle" && this.phase !== "failed") {
      this.stop();
      return;
    }
    const el = this.env.field();
    if (!el) return;
    if (document.activeElement !== el) {
      const known = this.focused;
      el.focus({ preventScroll: true });
      if (!known) el.setSelectionRange(el.value.length, el.value.length);
    }
    void this.start();
  }

  // key handles a key of the field: true when dictation took it (the field must not type it).
  key(e: KeyPress): boolean {
    const client = this.env.client();
    const value = this.env.field()?.value ?? "";
    switch (dictationKey(e, value, this.phase, !!client && !unsupported)) {
      case "start":
        void this.start();
        return true;
      case "install":
        this.install();
        return true;
      case "stop":
        this.stop();
        return true;
      case "cancel":
        this.cancel();
        return false;
      default:
        return false;
    }
  }

  // prepare has djinn up load the speech model ahead, for an empty field that got the focus: Space there dictates, and
  // its first words then come without waiting for the model. Once per PREPARE_MS for the page; a model not installed
  // is left to Space.
  prepare() {
    this.focused = true;
    const client = this.env.client();
    if (!client || unsupported || this.phase !== "idle") return;
    if ((this.env.field()?.value ?? "") !== "") return;
    const now = Date.now();
    if (now - preparedAt < PREPARE_MS) return;
    preparedAt = now;
    void client.prepare({}).catch(() => {
      preparedAt = -Infinity;
    });
  }

  // start reads whether dictation can run, then listens; a model not installed is offered first.
  async start() {
    const client = this.env.client();
    if (!client) return;
    if (dictating.field && dictating.field !== this) dictating.field.stop();
    dictating.field = this;
    const gen = this.begin();
    this.set({ phase: "checking", partial: "", note: "" });
    let status;
    try {
      status = await client.status({});
    } catch (error) {
      if (gen === this.gen) this.broken(message(error));
      return;
    }
    if (gen !== this.gen) return;
    if (!status.supported) {
      unsupported = true;
      this.fail(t("dictation.unsupported"));
      return;
    }
    if (!status.installed) {
      this.set({ phase: "absent", note: t("dictation.absent") });
      return;
    }
    if (!status.microphone) {
      this.fail(t("dictation.no_microphone"));
      return;
    }
    await this.listen(client, gen, status.loaded);
  }

  // install downloads the model, once for the whole page, then listens if the field still waits for it.
  install() {
    const client = this.env.client();
    if (!client) return;
    const gen = this.gen;
    this.set({
      phase: "installing",
      note: t("dictation.installing", { percent: 0 }),
    });
    const progress = (percent: number) => {
      if (gen === this.gen && this.phase === "installing")
        this.set({ note: t("dictation.installing", { percent }) });
    };
    progressListeners.add(progress);
    this.stopProgress = () => progressListeners.delete(progress);
    installing ??= (async () => {
      for await (const p of client.install({}))
        for (const listener of progressListeners)
          listener(percentOf(p.doneBytes, p.totalBytes));
    })().finally(() => {
      installing = undefined;
    });
    installing.then(
      () => {
        this.stopProgress?.();
        if (gen === this.gen && this.phase === "installing") void this.start();
      },
      (error: unknown) => {
        this.stopProgress?.();
        if (gen === this.gen && this.phase === "installing")
          this.broken(message(error));
      },
    );
  }

  // listen opens the microphone; loaded tells whether the speech model is loaded already, else the field and the eye
  // say it loads until READY.
  private async listen(client: Client, gen: number, loaded: boolean) {
    const abort = new AbortController();
    this.abort = abort;
    this.keep = true;
    this.heard = -1;
    this.settled = undefined;
    this.hear(0);
    this.set({
      phase: "listening",
      partial: "",
      note: "",
      ready: loaded,
      spot: this.cursor(),
    });
    eyeDictating(true, !loaded);
    // The last failure, while nothing was heard after it: a dictation that ends on it (its model did not load) failed.
    let failure = "";
    try {
      for await (const event of client.start(
        { field: this.id },
        { signal: abort.signal },
      )) {
        if (gen !== this.gen) return;
        if (event.kind !== DictationEventKind.LEVEL) failure = "";
        switch (event.kind) {
          case DictationEventKind.PARTIAL:
            this.heard = event.utterance;
            this.set({ partial: event.text });
            break;
          case DictationEventKind.FINAL:
            if (this.keep) this.final(event.utterance, event.text);
            this.set({ partial: "" });
            break;
          case DictationEventKind.FAILED:
            failure = event.error;
            this.say(event.error);
            break;
          case DictationEventKind.READY:
            this.set({ ready: true });
            if (dictating.field === this) eyeDictating(true);
            break;
          case DictationEventKind.LEVEL:
            // While it stops, the microphone is closed: the meter stays dark.
            if (this.phase === "listening")
              this.hear(meterOf(event.level, event.speech));
            break;
        }
      }
      if (gen !== this.gen) return;
      if (failure) this.broken(failure);
      else this.end();
    } catch (error) {
      if (gen !== this.gen) return;
      // Stopped before its microphone opened, the stream ends cancelled: no failure.
      if (abort.signal.aborted || this.phase === "stopping") this.end();
      else this.broken(message(error));
    }
  }

  // cursor is the spot of the field's cursor, its selection included.
  private cursor(): Spot {
    const el = this.env.field();
    if (!el) return atEnd("");
    const start = el.selectionStart ?? el.value.length;
    const end = Math.max(start, el.selectionEnd ?? start);
    return {
      before: el.value.slice(0, start),
      picked: el.value.slice(start, end),
      after: el.value.slice(end),
    };
  }

  // put writes the field's text as next has it, from what it holds at from: the cursor goes after the words, or stays
  // on the text around them where a click put it since.
  private put(from: Spot, next: Spot) {
    const el = this.env.field();
    if (!el) return;
    const text = spotText(next);
    if (text !== el.value) {
      const tail = el.value.length - from.after.length;
      const moved = (at: number) =>
        at < from.before.length
          ? at
          : at > tail
            ? at + text.length - el.value.length
            : next.before.length;
      const start = el.selectionStart ?? tail;
      this.env.write(text, moved(start), moved(el.selectionEnd ?? start));
    }
    this.set({ spot: next });
  }

  // final writes an utterance's settled text at the cursor the dictation started on, after the words it wrote already.
  // Once a click settled the partial into the field, the final replaces it while the field still holds what was
  // written; a field sent or changed since keeps what it has.
  private final(utterance: number, text: string) {
    const value = this.env.field()?.value ?? "";
    const spot = this.view.spot;
    const held = value === spotText(spot);
    const settled = this.settled;
    if (!settled) {
      const from = held ? spot : atEnd(value);
      this.put(from, insertSaid(from, text, this.env.limit()));
      return;
    }
    if (!held) return;
    const from = settled.utterance === utterance ? settled.from : spot;
    this.put(
      { ...from, after: spot.after },
      insertSaid(from, text, this.env.limit()),
    );
    this.settled = { utterance: -1, from };
  }

  // settle writes the partial shown into the field now, as if it were final: a click on Send reads the field at once
  // and sends the words seen grey with it. A second click on the same utterance, its partial grown meanwhile, replaces
  // what the first wrote while the field still holds it, never appends after it: ignoring it would lose the newer
  // words a click on Send must carry.
  settle() {
    if (this.phase !== "listening" && this.phase !== "stopping") return;
    if (!this.view.partial) return;
    const value = this.env.field()?.value ?? "";
    const spot = this.view.spot;
    const held = value === spotText(spot);
    const settled = this.settled;
    const from =
      held && settled?.utterance === this.heard
        ? settled.from
        : held
          ? spot
          : atEnd(value);
    const next = insertSaid(from, this.view.partial, this.env.limit());
    if (spotText(next) === value) return;
    this.put(held ? { ...from, after: spot.after } : from, next);
    this.settled = { utterance: this.heard, from };
    this.set({ partial: "" });
  }

  // stop closes the microphone: the utterance under way gets its final, written, then the dictation ends. Before it
  // listens, it simply ends.
  stop() {
    if (this.phase === "stopping") return;
    if (this.phase !== "listening") {
      this.cancel();
      return;
    }
    this.set({ phase: "stopping" });
    this.hear(0);
    void this.env
      .client()
      ?.stop({ field: this.id })
      .catch(() => {});
    clearTimeout(this.timer);
    const gen = this.gen;
    // A stream that never ends is cut: its last final is lost, the field freed.
    this.timer = setTimeout(() => {
      if (gen !== this.gen) return;
      this.abort?.abort();
      this.end();
    }, STOP_MS);
  }

  // cancel ends the dictation now: what it still hears is not written.
  cancel() {
    if (this.phase === "idle") return;
    const listening = this.phase === "listening" || this.phase === "stopping";
    this.keep = false;
    this.abort?.abort();
    if (listening)
      void this.env
        .client()
        ?.stop({ field: this.id })
        .catch(() => {});
    this.end();
  }

  private begin() {
    clearTimeout(this.timer);
    clearTimeout(this.noteTimer);
    this.stopProgress?.();
    return ++this.gen;
  }

  private end() {
    this.begin();
    this.abort = undefined;
    this.hear(0);
    if (dictating.field === this) {
      dictating.field = undefined;
      eyeDictating(false);
    }
    this.set(IDLE);
  }

  private fail(note: string) {
    const gen = this.begin();
    this.hear(0);
    if (dictating.field === this) {
      dictating.field = undefined;
      eyeDictating(false);
    }
    this.set({ phase: "failed", partial: "", note });
    this.timer = setTimeout(() => {
      if (gen === this.gen) this.set(IDLE);
    }, FAILED_MS);
  }

  // broken says dictation itself failed, and why.
  private broken(error: string) {
    this.fail(t("dictation.failed", { error }));
  }

  // say shows a failure the dictation goes on after, for a moment.
  private say(note: string) {
    clearTimeout(this.noteTimer);
    this.set({ note });
    this.noteTimer = setTimeout(() => this.set({ note: "" }), FAILED_MS);
  }
}

// useDictation gives a field its dictation: key, to call first on each key (true: the key is taken), and ghost, to
// render beside the field (the grey words and the notes, over the page). fit, for a field that fits its height to its
// text (a TextField), fits it again with a floor: the height its text and the grey words after it take.
export function useDictation(
  field: RefObject<Field | null>,
  write: DictationEnv["write"],
  limit: DictationEnv["limit"],
  fit?: (atLeast?: number) => void,
) {
  const djinn = useDjinn();
  const id = useId();
  const [view, setView] = useState(IDLE);
  const env = useRef<DictationEnv>({
    client: () => djinn?.clients.dictation,
    field: () => field.current,
    write,
    limit,
    show: setView,
  });
  env.current.client = () => djinn?.clients.dictation;
  env.current.write = write;
  env.current.limit = limit;
  const [dictation] = useState(
    () =>
      new FieldDictation(`field${id}`, {
        client: () => env.current.client(),
        field: () => env.current.field(),
        write: (text, start, end) => env.current.write(text, start, end),
        limit: () => env.current.limit(),
        show: (next) => env.current.show(next),
      }),
  );
  useEffect(() => () => dictation.cancel(), [dictation]);
  useLayoutEffect(() => {
    if (field.current) dictations.set(field.current, dictation);
  }, [dictation, field]);

  const on = view.phase !== "idle";
  // A click anywhere, the field losing the focus (the window losing it takes it from the field too), or the window
  // going out of sight, stops it: hidden, WebKitGTK keeps the page's focus and sends no blur, and the microphone stayed
  // open in a window nobody sees (W1949).
  useEffect(() => {
    if (!on || view.phase === "failed") return;
    const el = field.current;
    const stop = () => dictation.stop();
    // A click may be on Send, whose handler reads the field at once: the words shown grey are written first. A
    // microphone button stops the dictation by itself: stopped here first, its click would start another.
    const click = (event: Event) => {
      const target = event.target as Element | null | undefined;
      if (target?.closest?.(`[${BUTTON}]`)) return;
      dictation.settle();
      dictation.stop();
    };
    const unseen = () => {
      if (document.hidden) stop();
    };
    window.addEventListener("pointerdown", click, true);
    document.addEventListener("visibilitychange", unseen);
    el?.addEventListener("blur", stop);
    return () => {
      window.removeEventListener("pointerdown", click, true);
      document.removeEventListener("visibilitychange", unseen);
      el?.removeEventListener("blur", stop);
    };
  }, [on, view.phase, dictation, field]);
  // Its placeholder hides under the words heard.
  const listening = view.phase === "listening" || view.phase === "stopping";
  useLayoutEffect(() => {
    const el = field.current;
    if (!el || !listening) return;
    el.setAttribute("data-dictating", "");
    return () => el.removeAttribute("data-dictating");
  }, [listening, field]);

  return {
    key: (e: KeyPress) => dictation.key(e),
    // focus, on the field's focus: an empty field may dictate soon, the model loads ahead.
    focus: () => dictation.prepare(),
    ghost: on ? (
      <DictationGhost
        field={field}
        view={view}
        dictation={dictation}
        fit={fit}
      />
    ) : null,
  };
}

// DictateButton is the microphone left of a field's paper clip: a click starts the field's dictation at its cursor, with
// text in it or not, and another stops it. It never takes the focus from the field, which would stop it. Where
// dictation cannot run, or fails, the field says why (its note).
export function DictateButton({
  field,
  className = "",
  disabled,
}: {
  field: RefObject<Field | null>;
  className?: string;
  disabled?: boolean;
}) {
  const djinn = useDjinn();
  const phase = useSyncExternalStore<DictationPhase>(
    subscribePhases,
    () => (field.current && dictations.get(field.current)?.phase) ?? IDLE.phase,
    () => IDLE.phase,
  );
  if (!djinn) return null;
  const on = phase !== "idle" && phase !== "failed" && phase !== "absent";
  const mark = { [BUTTON]: on ? "on" : "" };
  return (
    <TooltipButton
      {...mark}
      className={`${className} dictate`}
      disabled={disabled}
      onMouseDown={(event) => event.preventDefault()}
      onClick={() => {
        if (field.current) dictations.get(field.current)?.toggle();
      }}
      label={t(on ? "dictation.stop" : "dictation.start")}
      // While it listens, no tooltip: it would cover the words that come.
      tooltip={on ? "" : t("dictation.start_hint")}
    >
      <Mic size={14} aria-hidden="true" />
    </TooltipButton>
  );
}

// The field's text metrics and color, copied onto the ghost so its words fall where the field's would.
const COPIED = [
  "color",
  "fontFamily",
  "fontSize",
  "fontWeight",
  "fontStyle",
  "lineHeight",
  "letterSpacing",
  "wordSpacing",
  "textIndent",
  "textTransform",
  "tabSize",
  "boxSizing",
  "paddingTop",
  "paddingRight",
  "paddingBottom",
  "paddingLeft",
  "borderTopWidth",
  "borderRightWidth",
  "borderBottomWidth",
  "borderLeftWidth",
  "direction",
  "textAlign",
] as const;

// cutOf is how the field's scrolling parents cut it, as a clip path for its copy, which lies over the page.
function cutOf(el: Field, rect: DOMRect): string | undefined {
  let { top, right, bottom, left } = rect;
  for (let up = el.parentElement; up; up = up.parentElement) {
    const { overflow, display } = window.getComputedStyle(up);
    // A parent without a box (display: contents) cuts nothing.
    if (overflow === "visible" || display === "contents") continue;
    const box = up.getBoundingClientRect();
    top = Math.max(top, box.top);
    right = Math.min(right, box.right);
    bottom = Math.min(bottom, box.bottom);
    left = Math.max(left, box.left);
  }
  const cuts = [
    top - rect.top,
    rect.right - right,
    rect.bottom - bottom,
    left - rect.left,
  ];
  if (!cuts.some((cut) => cut > 0)) return undefined;
  return `inset(${cuts.map((cut) => `${cut}px`).join(" ")})`;
}

interface Place {
  box: CSSProperties;
  text: CSSProperties;
  value: string;
  line: boolean;
}

function placeOf(el: Field): Place {
  const rect = el.getBoundingClientRect();
  const box: CSSProperties = {
    left: rect.left,
    top: rect.top,
    width: rect.width,
    height: rect.height,
  };
  const text: CSSProperties = {};
  if (typeof window.getComputedStyle === "function") {
    const style = window.getComputedStyle(el);
    const out = text as Record<string, string>;
    for (const name of COPIED) out[name] = style[name];
    // A field that scrolls wraps its text short of its scroll bar.
    const bar =
      el.offsetWidth -
      el.clientWidth -
      Number.parseFloat(style.borderLeftWidth) -
      Number.parseFloat(style.borderRightWidth);
    if (bar > 0) text.right = bar;
    text.clipPath = cutOf(el, rect);
  }
  return { box, text, value: el.value, line: el.nodeName === "INPUT" };
}

// DictationMeter shows the sound the microphone hears: METER_BARS bars, lit by its loudness, saffron while it is
// speech; all dark when no sound comes. It renders alone at each level.
function DictationMeter({ dictation }: { dictation: FieldDictation }) {
  const shape = useSyncExternalStore(
    dictation.subscribeMeter,
    dictation.meter,
    dictation.meter,
  );
  const lit = shape % METER_SPEECH;
  return (
    <div
      className="dictation-meter"
      data-lit={lit}
      data-speech={shape >= METER_SPEECH ? "" : undefined}
      aria-hidden="true"
    >
      <Mic size={12} aria-hidden="true" />
      {Array.from({ length: METER_BARS }, (_, i) => (
        <span
          key={i}
          className={`dictation-meter-bar${i < lit ? " is-lit" : ""}`}
        />
      ))}
    </div>
  );
}

// heardHeight is the height the copy's words take, its text and the grey words after it, in the unit of a
// textarea's scrollHeight (text and padding): the copy is laid as tall as the field, its words clipped under it, so
// it is measured unbound for a moment. NaN where nothing lays it out (a test's DOM).
function heardHeight(copy: HTMLElement): number {
  const { bottom, height } = copy.style;
  copy.style.bottom = "auto";
  copy.style.height = "auto";
  const full = Number(copy.scrollHeight);
  copy.style.bottom = bottom;
  copy.style.height = height;
  return full;
}

// DictationGhost lies over the field, taking no pointer: a copy of its text, invisible, with the partial in grey at the
// cursor (or "Listening" while nothing is heard yet in an empty field), scrolled as the field is, or further to keep
// the words heard in sight. While a field with text hears words, its own text hides and the copy shows instead: the
// text after the cursor makes room for the grey words, as it will for the settled ones. Then the meter on its top right; the note under
// the field; and the place the eye holds its microphone, by the field's left. A field that fits its height to its
// text (fit) grows with the grey words as with typed ones, and shrinks back when they are replaced or dropped: the
// end of a sentence heard is never cut under the field (W1940).
function DictationGhost({
  field,
  view,
  dictation,
  fit,
}: {
  field: RefObject<Field | null>;
  view: DictationView;
  dictation: FieldDictation;
  fit?: (atLeast?: number) => void;
}) {
  const [place, setPlace] = useState<Place | undefined>(undefined);
  const mirror = useRef<HTMLDivElement>(null);
  const grey = useRef<HTMLSpanElement>(null);
  // Placed again at each view, and after a scroll or a resize, once per frame.
  useLayoutEffect(() => {
    const el = field.current;
    if (el) setPlace(placeOf(el));
  }, [field, view]);
  useEffect(() => {
    let frame = 0;
    const soon = () => {
      if (frame) return;
      frame = window.requestAnimationFrame(() => {
        frame = 0;
        const el = field.current;
        if (el) setPlace(placeOf(el));
      });
    };
    window.addEventListener("scroll", soon, true);
    window.addEventListener("resize", soon);
    return () => {
      if (frame) window.cancelAnimationFrame(frame);
      window.removeEventListener("scroll", soon, true);
      window.removeEventListener("resize", soon);
    };
  }, [field]);
  const listening = view.phase === "listening" || view.phase === "stopping";
  const value = place?.value ?? "";
  const spot = value === spotText(view.spot) ? view.spot : atEnd(value);
  const shown = insertSaid(spot, listening ? view.partial : "");
  const heard = shown.before.slice(spot.before.length);
  const waiting = listening && !heard && value === "";
  const inText = !!heard && value !== "";
  // A field with text has no room to say the model loads: its note does.
  const note =
    view.note ||
    (listening && !view.ready && value !== "" ? t("dictation.loading") : "");
  const width = place?.box.width;
  // The field fits its text and the words shown after it, each time they or its width change; placed again after,
  // the ghost keeps its height. Declared after the placing at each view, so its place is the last one set.
  const fitting = useRef(fit);
  fitting.current = fit;
  useLayoutEffect(() => {
    const el = field.current;
    const copy = mirror.current;
    if (!fitting.current || !el || !copy) return;
    const need = heardHeight(copy);
    if (!Number.isFinite(need)) return;
    const before = el.getBoundingClientRect().height;
    fitting.current(need);
    if (el.getBoundingClientRect().height !== before) setPlace(placeOf(el));
  }, [field, listening, value, heard, waiting, width]);
  useLayoutEffect(() => {
    const el = field.current;
    if (!el || !inText) return;
    el.setAttribute("data-dictating-text", "");
    return () => el.removeAttribute("data-dictating-text");
  }, [field, inText]);
  // Ended, the field fits its own text: words dropped with a cancel leave no height behind them.
  useLayoutEffect(() => () => fitting.current?.(), []);
  useLayoutEffect(() => {
    const el = field.current;
    const copy = mirror.current;
    if (!el || !copy) return;
    const words = grey.current;
    // The scroll that shows the end of the words heard, when the field's does not.
    const past = (from: number, end: number, size: number, pad: unknown) =>
      Math.max(
        from,
        words ? end + (Number.parseFloat(String(pad)) || 0) - size || 0 : 0,
      );
    copy.scrollTop = past(
      el.scrollTop,
      (words?.offsetTop ?? 0) + (words?.offsetHeight ?? 0),
      copy.clientHeight,
      copy.style.paddingBottom,
    );
    copy.scrollLeft = past(
      el.scrollLeft,
      place?.line ? (words?.offsetLeft ?? 0) + (words?.offsetWidth ?? 0) : 0,
      copy.clientWidth,
      copy.style.paddingRight,
    );
  });
  if (!place || typeof document === "undefined") return null;
  return createPortal(
    <div
      className="dictation-ghost"
      style={place.box}
      data-phase={view.phase}
      data-anchor-skip=""
    >
      {listening && <EyePerch name={DICTATION_PERCH} />}
      {listening && <DictationMeter dictation={dictation} />}
      {listening && (
        <div
          ref={mirror}
          className={`dictation-mirror${place.line ? " is-line" : ""}${inText ? " in-text" : ""}`}
          style={place.text}
          aria-hidden="true"
        >
          <span className="dictation-said">{heard ? spot.before : value}</span>
          {heard && (
            <span ref={grey} className="dictation-partial">
              {heard}
            </span>
          )}
          {heard && shown.after && (
            <span className="dictation-said">{shown.after}</span>
          )}
          {waiting && (
            <span className="dictation-listening">
              {t(view.ready ? "dictation.listening" : "dictation.loading")}
            </span>
          )}
        </div>
      )}
      {note && (
        <div className="dictation-note" role="status">
          {note}
        </div>
      )}
    </div>,
    document.body,
  );
}
