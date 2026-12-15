// What the Djinn's eye decides (djinn-eye.tsx, Decision Q38 A, tilasm L13 v2): where it rests and how it looks, from
// what the window already knows; the path it flies from one place to the next; and how long the calm gate holds it.
// Pure, so the Node tests read it without a page.

// How present the Djinn is, a choice of the personal space: alive (the eye goes where the focus is), discreet (it stays in the
// seal and only changes its state), or none.
export type Presence = "alive" | "discreet" | "none";

export const presences: readonly Presence[] = ["alive", "discreet", "none"];

// The state of the driven lead's batch, as the eye shows it (Decision Q112 B, tilasm L44 v3): thinking (blue, wandering
// gaze) while a batch runs, done (gold flame burst) when it finishes, failed (red, heavy lid) when it fails.
export type BatchMood = "thinking" | "done" | "failed";

// The eye's moods: waking (closed in the seal before the stream answers for the first time), asleep (the lead is
// stopped), restarting (Djinn's stream is cut), resting (home, awake), reading (the questions' reading line, or a
// question that has the focus), watching (a tab has it), listening (Write to the Djinn), thinking (a batch of the
// driven lead runs), failed (its batch failed), dictating (it holds a microphone while a field dictates).
export type Mood =
  | "waking"
  | "asleep"
  | "restarting"
  | "resting"
  | "watching"
  | "reading"
  | "listening"
  | "thinking"
  | "failed"
  | "dictating";

export interface EyeSignals {
  presence: Presence;
  // Djinn's stream answers.
  live: boolean;
  // Djinn's stream has answered at least once (false before the first Watch message: the eye wakes).
  everLive?: boolean;
  // Wishes are still being read for the first time.
  wishesReading?: boolean;
  // What runs (tasks) is still being read.
  runsReading?: boolean;
  // The page's lead is stopped, or could not start; undefined on a page without one.
  stopped?: boolean;
  // A question of the page holds up a worker.
  blocking: boolean;
  // Something else waits for the developer on the page: a worker waiting, a lit ifrit.
  needs: boolean;
  // An unseen message from the lead waits in the bubble on Write to the Djinn: the eye comes to its socket.
  speaking?: boolean;
  // The state of the driven lead's batch: thinking while it runs, done as it finishes, failed when it stops on error.
  batch?: BatchMood;
  // A field of the window dictates: the eye holds a microphone, by the field.
  dictating?: boolean;
  // The dictation waits for its speech model, which loads: the microphone the eye holds stays unlit (W1946).
  dictationLoading?: boolean;
  // The places shown now: "home" (the seal), "reading" (the questions' reading line), "pill" (Write to the Djinn), "q:<question id>", "tab:<view>", "dictation" (by the field that dictates).
  perches: ReadonlySet<string>;
  // The place of the element that has the focus, if it has one: its question, Write to the Djinn, its tab.
  focus?: string;
}

export interface EyeTarget {
  // Where the eye rests; empty, nowhere.
  perch: string;
  mood: Mood;
  // The flame shines: something waits for the developer.
  shine: boolean;
  // Set for 2.65 s after a batch finishes: double blink and gold flame burst.
  end?: "done";
  // Dictating, the speech model still loads: the microphone held stays unlit, its waves still, until the words can
  // come.
  loading?: true;
}

export const questionPerch = (id: string) => `q:${id}`;
export const tabPerch = (view: string) => `tab:${view}`;
// The perch by the field that dictates, when the field has no place of its own (dictation.tsx).
export const DICTATION_PERCH = "dictation";

// eyeTarget is where the eye rests and how: home while the stream wakes, is cut, the lead is stopped, or the wishes read;
// in the socket of Write to the Djinn while the lead speaks in its bubble or runs a batch; else by the element that has
// the focus, and only there (W259): its question, Write to the Djinn, its tab. While questions read for more than 150 ms
// without focus, it reads the questions' reading line ("reading"); with the focus on nothing that has a place, it
// listens on Write to the Djinn, the Djinn's own place; with that not shown, home. When a batch runs or failed, its
// color overrides the mood; when a batch just finished, end="done" plays the gold flame burst. While a field dictates,
// it holds a microphone: at the place of the field, if it has one, else by the field itself ("dictation"); with a
// discreet presence, home. The microphone stays unlit while the speech model loads (loading).
export function eyeTarget(s: EyeSignals): EyeTarget {
  const target = eyeAt(s);
  return target.mood === "dictating" && s.dictationLoading
    ? { ...target, loading: true }
    : target;
}

// dropsMicrophone is whether the eye, shown in a mood, puts its microphone down before it may leave for its target: the
// dictation ended. The calm gate can hold it by the field as long as the field keeps the focus or the window is at rest,
// and a microphone still lit there would say that the field listens (W1949).
export function dropsMicrophone(
  shown: string | undefined,
  target: EyeTarget,
): boolean {
  return shown === "dictating" && target.mood !== "dictating";
}

function eyeAt(s: EyeSignals): EyeTarget {
  if (s.presence === "none")
    return { perch: "", mood: "resting", shine: false };
  const home = s.perches.has("home") ? "home" : "";
  if (!s.live)
    return {
      perch: home,
      mood: s.everLive === false ? "waking" : "restarting",
      shine: false,
    };
  if (s.stopped) return { perch: home, mood: "asleep", shine: false };
  const shine = s.needs || s.blocking;
  if (s.wishesReading) return { perch: home, mood: "resting", shine };
  const batchMood =
    s.batch === "thinking" || s.batch === "failed" ? s.batch : undefined;
  const end = s.batch === "done" ? { end: "done" as const } : undefined;
  if (s.presence === "alive") {
    if (s.dictating) {
      const at =
        s.focus && s.perches.has(s.focus)
          ? s.focus
          : s.perches.has(DICTATION_PERCH)
            ? DICTATION_PERCH
            : "";
      if (at) return { perch: at, mood: "dictating", shine };
    }
    if (s.speaking && s.perches.has("pill"))
      return { perch: "pill", mood: batchMood ?? "listening", shine, ...end };
    if (s.focus && s.perches.has(s.focus) && s.focus !== "pill")
      return {
        perch: s.focus,
        mood: moodAt(s.focus),
        shine,
      };
    if (s.batch && s.perches.has("pill"))
      return { perch: "pill", mood: batchMood ?? "listening", shine, ...end };
    if (s.perches.has("reading"))
      return { perch: "reading", mood: "reading", shine };
    if (s.perches.has("pill"))
      return { perch: "pill", mood: batchMood ?? "listening", shine, ...end };
  }
  return {
    perch: home,
    mood: s.dictating
      ? "dictating"
      : (batchMood ?? (s.perches.has("reading") ? "reading" : "resting")),
    shine,
    ...end,
  };
}

const moodAt = (perch: string): Mood =>
  perch === "reading" || perch.startsWith("q:")
    ? "reading"
    : perch.startsWith("tab:")
      ? "watching"
      : perch === "pill"
        ? "listening"
        : "resting";

// eyeLook is where the iris turns while a region reads: down at the menu from the seal while wishes read, right towards
// What runs from a question or the seal while tasks still read. Undefined when everything it glances at is read, or when
// a batch drives the iris itself (thinking wanders, failed drops), or the microphone holds it (dictating).
export function eyeLook(s: EyeSignals, target: EyeTarget): Point | undefined {
  if (
    !s.live ||
    s.stopped ||
    !target.perch ||
    target.perch === "reading" ||
    target.mood === "thinking" ||
    target.mood === "failed" ||
    target.mood === "dictating"
  )
    return undefined;
  if (s.wishesReading && target.perch === "home") return { x: 1, y: 1.5 };
  if (s.runsReading) {
    if (target.perch.startsWith("q:")) return { x: 2.2, y: -0.4 };
    if (target.perch === "home") return { x: 2, y: 0.5 };
  }
  return undefined;
}

export interface Point {
  x: number;
  y: number;
}

export interface Flight {
  // From 0 to the end, evenly in time: the eye's centre and its scale at each step.
  steps: (Point & { scale: number })[];
  duration: number;
  // The Bezier's control point: the top of the curve.
  control: Point;
}

// The slow start and the slow stop of a flight.
export const easeInOut = (t: number) =>
  t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;

// flight is the path from one place to another: a quadratic Bezier whose top lifts towards the top of the window, or,
// along the questions column (nearly vertical), bows a little into the margin on its left; eased in and out, so the
// eye can be followed, and long with the distance (0.52 s to 1.1 s). Its scale goes from one place's to the other's,
// swelling a little half way.
export function flight(
  from: Point,
  to: Point,
  fromScale: number,
  toScale: number,
  count = 24,
): Flight {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const dist = Math.hypot(dx, dy) || 1;
  const column = Math.abs(dx) < 12;
  let nx = -dy / dist;
  let ny = dx / dist;
  if (column ? nx > 0 : ny > 0) {
    nx = -nx;
    ny = -ny;
  }
  const bend = column
    ? Math.min(dist * 0.12, 7)
    : Math.min(Math.max(dist * 0.22, 10), 140);
  const control = {
    x: (from.x + to.x) / 2 + nx * bend,
    y: (from.y + to.y) / 2 + ny * bend,
  };
  const steps = [];
  for (let i = 0; i <= count; i++) {
    const s = easeInOut(i / count);
    const u = 1 - s;
    steps.push({
      x: u * u * from.x + 2 * u * s * control.x + s * s * to.x,
      y: u * u * from.y + 2 * u * s * control.y + s * s * to.y,
      scale:
        (fromScale + (toScale - fromScale) * s) *
        (1 + 0.1 * Math.sin(Math.PI * s)),
    });
  }
  return {
    steps,
    duration: Math.round(Math.min(Math.max(480 + dist * 0.45, 520), 1100)),
    control,
  };
}

// What holds the eye where it is: the developer typing (a field has the focus, and the eye is not on its way to that
// field's place), a mouse button down, a dialog open, the window at rest; a scroll or a key a moment ago; a flight not
// landed. A field that dictates calls the eye to its microphone (toDictation): neither typing nor a dialog, which the
// field may be in, holds it.
export interface Calm {
  now: number;
  toDictation?: boolean;
  typing: boolean;
  pressed: boolean;
  dialog: boolean;
  still: boolean;
  quietUntil: number;
  flyingUntil: number;
}

// The quiet after a scroll and after a key out of a field, in ms.
export const AFTER_SCROLL = 700;
export const AFTER_KEY = 350;

// calmWait is how long before the eye may move: 0 now, a time in ms, or Infinity until something changes (the field
// loses the focus, the button comes up, the dialog closes, the window wakes).
export function calmWait(c: Calm): number {
  const held = !c.toDictation && (c.typing || c.dialog);
  if (held || c.pressed || c.still) return Infinity;
  return Math.max(0, c.quietUntil - c.now, c.flyingUntil - c.now);
}

// clampTo keeps a point inside a box, a margin from its edges: an eye that scrolled out of sight leaves from the edge.
export function clampTo(
  p: Point,
  box: { width: number; height: number },
  margin: number,
): Point {
  return {
    x: Math.min(Math.max(p.x, margin), box.width - margin),
    y: Math.min(Math.max(p.y, margin), box.height - margin),
  };
}

// How long an unseen reply or decided block comes back after a reload (24 hours, tilasm L13 v5).
export const LEAD_SAY_WINDOW_MS = 24 * 60 * 60 * 1000;
export const LEAD_SAY_SEEN_KEY = "djinn-lead-say-seen";
export const LEAD_LAST_SENT_KEY = "djinn-lead-last-sent";

export interface LeadSayBlock {
  id: string;
  kind: string;
  taskId?: string;
  content?: string;
  wishId?: string;
  position?: bigint | number;
  createTime?: { seconds?: bigint | number | string; nanos?: number };
}

// isLeadSayBlock tells a block the lead said to the window: kind reply or decided, and not a worker's block.
export function isLeadSayBlock(
  block: Pick<LeadSayBlock, "kind" | "taskId">,
): boolean {
  if (block.taskId) return false;
  const kind = (block.kind ?? "").toLowerCase();
  return kind === "reply" || kind === "decided";
}

// blockTimeMs is when a block was created, in ms since the epoch (0 when unset).
export function blockTimeMs(block: Pick<LeadSayBlock, "createTime">): number {
  if (!block.createTime) return 0;
  return (
    Number(block.createTime.seconds ?? 0) * 1000 +
    Math.floor((block.createTime.nanos ?? 0) / 1_000_000)
  );
}

// leadSayQueue orders the lead's unseen reply and decided blocks, oldest first: those that arrived while the window was
// open (freshIds) or within the last 24 hours when reloading.
export function leadSayQueue<T extends LeadSayBlock>(
  blocks: readonly T[],
  seen: ReadonlySet<string>,
  nowMs = Date.now(),
  freshIds?: ReadonlySet<string>,
): T[] {
  return blocks
    .filter((b) => {
      if (!isLeadSayBlock(b) || seen.has(b.id)) return false;
      if (freshIds?.has(b.id)) return true;
      const at = blockTimeMs(b);
      return at > 0 && nowMs - at <= LEAD_SAY_WINDOW_MS;
    })
    .slice()
    .sort(
      (a, b) =>
        blockTimeMs(a) - blockTimeMs(b) ||
        Number(a.position ?? 0) - Number(b.position ?? 0),
    );
}

// advanceLeadSay marks the front message of the queue seen and steps to the next one (or undefined when none remains).
export function advanceLeadSay<T extends Pick<LeadSayBlock, "id">>(
  queue: readonly T[],
  seen: ReadonlySet<string>,
): { seen: Set<string>; next: T | undefined; remaining: T[] } {
  const nextSeen = new Set(seen);
  if (queue[0]) nextSeen.add(queue[0].id);
  const remaining = queue.slice(1);
  return { seen: nextSeen, next: remaining[0], remaining };
}

// How long a message from the lead stays in the bubble once it shows (T70): an acknowledgement, then it fades. A faded
// message is seen, so it never comes back at a reload.
export const LEAD_SAY_SHOW_MS = 2 * 60 * 1000;

// LeadSayShown is the message at the front of the bubble and when it showed, in ms since the epoch.
export interface LeadSayShown {
  id: string;
  at: number;
}

// leadSayShown keeps when the front message showed while it stays at the front, and starts the clock of a new one.
export function leadSayShown(
  frontId: string | undefined,
  shown: LeadSayShown | undefined,
  nowMs: number,
): LeadSayShown | undefined {
  if (!frontId) return undefined;
  return shown?.id === frontId ? shown : { id: frontId, at: nowMs };
}

// leadSayLeftMs is how long the shown message stays before it fades: 0 once its time has passed.
export function leadSayLeftMs(
  shown: LeadSayShown,
  nowMs: number,
  showMs = LEAD_SAY_SHOW_MS,
): number {
  return Math.max(0, shown.at + showMs - nowMs);
}

// bubblePlace places Bubble B to the left of the pill when closed and at least minSidePx (22rem = 352px) fits, else
// above the composer.
export function bubblePlace(
  open: boolean,
  roomLeftPx: number,
  minSidePx = 352,
): "side" | "above" {
  return !open && roomLeftPx >= minSidePx ? "side" : "above";
}

type StoreLike = Pick<Storage, "getItem" | "setItem">;

const defaultStore = (): StoreLike | undefined =>
  typeof localStorage !== "undefined" ? localStorage : undefined;

export function readSeenIds(
  store: StoreLike | undefined = defaultStore(),
): Set<string> {
  if (!store) return new Set();
  try {
    const raw = store.getItem(LEAD_SAY_SEEN_KEY);
    if (!raw) return new Set();
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed)
      ? new Set(parsed.filter((x): x is string => typeof x === "string"))
      : new Set();
  } catch {
    return new Set();
  }
}

export function writeSeenIds(
  seen: ReadonlySet<string>,
  store: StoreLike | undefined = defaultStore(),
): void {
  if (!store) return;
  try {
    const list = [...seen].slice(-500);
    store.setItem(LEAD_SAY_SEEN_KEY, JSON.stringify(list));
  } catch {
    // Storage may be unavailable or full.
  }
}

export function readLastSent(
  wishId?: string,
  store: StoreLike | undefined = defaultStore(),
): string {
  if (!store) return "";
  try {
    const raw = store.getItem(LEAD_LAST_SENT_KEY);
    if (!raw) return "";
    const parsed = JSON.parse(raw) as Record<string, string>;
    return parsed?.[wishId || "_"] ?? parsed?.["_"] ?? "";
  } catch {
    return "";
  }
}

export function writeLastSent(
  wishId: string | undefined,
  text: string,
  store: StoreLike | undefined = defaultStore(),
): void {
  if (!store) return;
  const clean = text.replace(/\s+/g, " ").trim();
  if (!clean) return;
  try {
    const raw = store.getItem(LEAD_LAST_SENT_KEY);
    const parsed = raw ? (JSON.parse(raw) as Record<string, string>) : {};
    parsed[wishId || "_"] = clean;
    parsed["_"] = clean;
    store.setItem(LEAD_LAST_SENT_KEY, JSON.stringify(parsed));
  } catch {
    // Storage may be unavailable or full.
  }
}
