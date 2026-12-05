// What the sleep dialog offers (SleepQuestionDialog, L137): the shortcuts of a time, one click each; the tasks,
// azimas and requests a question can sleep until, found by one search; and what you type read as djinn question
// sleep --until reads it (internal/plan/sleep.go, parseWhen): a delay, a day, a day and an hour, an RFC 3339 time, the
// address of a request. Whatever else you type goes as it is, and Djinn says what it does not understand: every
// condition --until takes stays one the dialog can send.
import {
  AzimaState,
  type Question,
  type Task,
  TaskKind,
  TaskRole,
  TaskStatus,
} from "../../gen/ts/plan/v1/plan_pb";
import { language, t } from "../i18n";
import { taskStatusText } from "./format";

// SleepTime is a time a question sleeps until: when, said to the window's clock, and as --until takes it.
export interface SleepTime {
  at: Date;
  until: string;
}

// SleepShortcut is a time the dialog offers in one click.
export interface SleepShortcut extends SleepTime {
  id: "1h" | "tonight" | "tomorrow" | "monday" | "3d";
}

// atHour is the day days after now, at hour o'clock.
function atHour(now: Date, days: number, hour: number): Date {
  const d = new Date(now);
  d.setDate(d.getDate() + days);
  d.setHours(hour, 0, 0, 0);
  return d;
}

// rfc3339 says d as an RFC 3339 time to the minute, in the window's time zone, with its offset: Djinn reads the same
// moment whatever its own zone.
export function rfc3339(d: Date): string {
  const two = (n: number) => String(n).padStart(2, "0");
  const offset = -d.getTimezoneOffset();
  const sign = offset < 0 ? "-" : "+";
  const abs = Math.abs(offset);
  return (
    `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}` +
    `T${two(d.getHours())}:${two(d.getMinutes())}:00` +
    `${sign}${two(Math.floor(abs / 60))}:${two(abs % 60)}`
  );
}

// sleepShortcuts are the times the dialog offers at now, as L137 decided (Q803): in an hour, tonight at 18:00 (not
// after 17:00), tomorrow at 9:00, next Monday at 9:00, in three days. The weekend is not skipped: tomorrow on a Friday
// is Saturday. The delays go as delays, Djinn counting from its own now.
export function sleepShortcuts(now: Date): SleepShortcut[] {
  const monday = atHour(now, 1, 9);
  while (monday.getDay() !== 1) monday.setDate(monday.getDate() + 1);
  const shortcuts: SleepShortcut[] = [
    { id: "1h", at: new Date(now.getTime() + 3_600_000), until: "1h" },
    ...(now.getHours() < 17
      ? [{ id: "tonight" as const, at: atHour(now, 0, 18), until: "" }]
      : []),
    { id: "tomorrow", at: atHour(now, 1, 9), until: "" },
    { id: "monday", at: monday, until: "" },
    { id: "3d", at: new Date(now.getTime() + 3 * 86_400_000), until: "3d" },
  ];
  return shortcuts.map((s) => ({ ...s, until: s.until || rfc3339(s.at) }));
}

// pickTime is the time Pick… gives: days after today, at hour o'clock, or the day at midnight with no hour.
export function pickTime(
  now: Date,
  days: number,
  hour: number | undefined,
): SleepTime | undefined {
  const at = atHour(now, days, hour ?? 0);
  return at > now ? { at, until: rfc3339(at) } : undefined;
}

// requestAddress matches the web address of a pull request (…/pull/12) or a merge request (…/-/merge_requests/12), as
// Djinn does.
const requestAddress = /^https?:\/\/\S+\/(?:pull|-\/merge_requests)\/\d+\/?$/;

// Typed is what a text typed in the search says, when it says a time or a request rather than a search: a time to
// come, one past, or a request merged by its address.
export type Typed =
  | ({ kind: "time"; delay: boolean } & SleepTime)
  | { kind: "past" }
  | { kind: "url"; url: string };

// readTyped reads text as --until would, at now: undefined when it says neither a time nor a request's address.
export function readTyped(text: string, now: Date): Typed | undefined {
  let s = text.trim();
  if (/^merged:/i.test(s) && requestAddress.test(s.slice(7)))
    return { kind: "url", url: s.slice(7) };
  if (requestAddress.test(s)) return { kind: "url", url: s };
  s = s.replace(/^(?:at|time|date):/i, "");
  const time = (at: Date, until: string, delay = false): Typed =>
    at > now ? { kind: "time", at, until, delay } : { kind: "past" };
  let m = s.match(/^(\d{4})-(\d\d)-(\d\d)(?:[T ](\d\d?):(\d\d))?$/);
  if (m) {
    const at = new Date(+m[1], +m[2] - 1, +m[3], +(m[4] ?? 0), +(m[5] ?? 0));
    return time(at, rfc3339(at));
  }
  if (
    /^\d{4}-\d\d-\d\dT\d\d:\d\d(?::\d\d(?:\.\d+)?)?(?:Z|[+-]\d\d:\d\d)$/i.test(
      s,
    )
  ) {
    const at = new Date(s);
    return Number.isNaN(at.getTime()) ? undefined : time(at, s);
  }
  m = s.match(/^(\d\d?):(\d\d)$/);
  if (m && +m[1] < 24 && +m[2] < 60) {
    const at = new Date(now);
    at.setHours(+m[1], +m[2], 0, 0);
    if (at <= now) at.setDate(at.getDate() + 1);
    return time(at, rfc3339(at));
  }
  m = s.match(/^(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?$/);
  if (m && (m[1] || m[2] || m[3])) {
    const minutes = (+(m[1] ?? 0) * 24 + +(m[2] ?? 0)) * 60 + +(m[3] ?? 0);
    if (minutes === 0) return { kind: "past" };
    return time(new Date(now.getTime() + minutes * 60_000), s, true);
  }
  return undefined;
}

// SleepGroup is a group of what the search finds.
export type SleepGroup = "tasks" | "azimas" | "requests";

// SleepItem is a task, an azima or a request the search can find: what it sleeps until, as --until takes it.
export interface SleepItem {
  group: SleepGroup;
  code: string;
  title: string;
  // Where it stands, in a word; for the question's own task, that it is.
  status: string;
  // The task the question is about, or that asked it: first when nothing is typed.
  own: boolean;
  // A request's address, which the search finds too.
  url?: string;
  until: string;
}

// sleepTasks are the tasks of a wish a question can sleep until, those not over yet (plan.over): work and azimas,
// never a question's worker nor a watcher.
export function sleepTasks(tasks: readonly Task[]): Task[] {
  return tasks.filter((task) => {
    if (task.role !== TaskRole.UNSPECIFIED || task.babysit) return false;
    switch (task.status) {
      case TaskStatus.DONE:
        return (
          task.kind === TaskKind.AZIMA && task.azima?.state !== AzimaState.DONE
        );
      case TaskStatus.STOPPED:
      case TaskStatus.CANCELLED:
        return false;
    }
    return true;
  });
}

// sleepRequests are the pull or merge requests a question can sleep until: those a watcher of the wish babysits, not
// merged yet.
export function sleepRequests(tasks: readonly Task[]): Task[] {
  return tasks.filter((task) => task.babysit?.url && !task.babysit.doneTime);
}

// sleepItems are what the search of question's dialog finds among tasks, its wish's: the tasks, the azimas, then the
// requests to merge.
export function sleepItems(
  question: Pick<Question, "aboutTaskId" | "taskId">,
  tasks: readonly Task[],
): SleepItem[] {
  const ownId = question.aboutTaskId || question.taskId;
  const open = sleepTasks(tasks);
  const task = (x: Task): SleepItem => ({
    group: x.kind === TaskKind.AZIMA ? "azimas" : "tasks",
    code: x.code,
    title: x.title,
    status: x.id === ownId ? t("sleep_dialog.own_task") : taskStatusText(x),
    own: x.id === ownId,
    until: x.code,
  });
  const request = (x: Task): SleepItem => {
    const number = x.babysit?.url.match(/(\d+)\/?$/)?.[1];
    return {
      group: "requests",
      code: x.code,
      title: number ? `#${number} · ${x.title}` : x.title,
      status: t("sleep_dialog.is_merged"),
      own: false,
      url: x.babysit?.url,
      until: `merged:${x.code}`,
    };
  };
  return [
    ...open.filter((x) => x.kind !== TaskKind.AZIMA).map(task),
    ...open.filter((x) => x.kind === TaskKind.AZIMA).map(task),
    ...sleepRequests(tasks).map(request),
  ];
}

// searchSleep finds query among items, leaving those taken: in their groups, the most fitting first (the code itself,
// a code that starts so, a word of the title, then a request's address), the question's own task first when nothing
// is typed.
export function searchSleep(
  items: readonly SleepItem[],
  query: string,
  taken: ReadonlySet<string>,
): SleepItem[] {
  const q = query.trim().toLowerCase();
  const groups: SleepGroup[] = ["tasks", "azimas", "requests"];
  const score = (item: SleepItem) => {
    if (!q) return item.own ? 0 : 1;
    const code = item.code.toLowerCase();
    if (code === q) return 0;
    if (code.startsWith(q)) return 1;
    if (item.title.toLowerCase().includes(q)) return 2;
    if (item.url?.toLowerCase().includes(q)) return 3;
    return -1;
  };
  const found = items
    .filter((item) => !taken.has(item.until))
    .map((item, at) => ({ item, at, score: score(item) }))
    .filter((x) => x.score >= 0);
  // The own task leads its group, and its group leads the others, when nothing is typed.
  const lead = !q && found.find((x) => x.item.own)?.item.group;
  const rank = (g: SleepGroup) => (g === lead ? -1 : groups.indexOf(g));
  found.sort(
    (a, b) =>
      rank(a.item.group) - rank(b.item.group) ||
      a.score - b.score ||
      a.at - b.at,
  );
  return found.map((x) => x.item);
}

// whenText says a time to wake at, from now: Today 18:00, Tomorrow 09:00, Mon 7 Dec 09:00.
export function whenText(at: Date, now: Date, lang = language): string {
  const time = at.toLocaleTimeString(lang, {
    hour: "2-digit",
    minute: "2-digit",
  });
  const tomorrow = new Date(now);
  tomorrow.setDate(tomorrow.getDate() + 1);
  if (at.toDateString() === now.toDateString())
    return t("sleep_dialog.today", { time });
  if (at.toDateString() === tomorrow.toDateString())
    return t("sleep_dialog.tomorrow_at", { time });
  const day = at.toLocaleDateString(lang, {
    weekday: "short",
    day: "numeric",
    month: "short",
    ...(at.getFullYear() !== now.getFullYear() ? { year: "numeric" } : {}),
  });
  return t("sleep_dialog.day_at", { day, time });
}
