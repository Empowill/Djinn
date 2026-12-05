// SleepQuestionDialog puts an open question to sleep until what you pick holds, all of it (L137, W1398): a time in
// one click among the shortcuts, or a finer one under Pick…, and the tasks, azimas and requests one search finds,
// which also reads what you type as djinn question sleep --until does (src/data/sleep.ts). What you pick shows as
// tokens you can take off, and a line says when it wakes. The common case is three clicks: the moon, Tomorrow 9:00,
// Sleep. By keys, the search has the focus: the arrows and Enter pick, Ctrl+Enter puts it to sleep.
// It leaves the questions column until then; Djinn wakes it, the Djinn checks it, and it comes first.
import { Moon, Search, X } from "lucide-react";
import {
  type FormEvent,
  type KeyboardEvent,
  type ReactNode,
  Fragment,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";

import type { Question, Task } from "../gen/ts/plan/v1/plan_pb";
import { message } from "./data/client";
import {
  type SleepGroup,
  type SleepItem,
  type SleepShortcut,
  type SleepTime,
  type Typed,
  pickTime,
  readTyped,
  searchSleep,
  sleepItems,
  sleepShortcuts,
  whenText,
} from "./data/sleep";
import { ModalFrame } from "./frame";
import { type TextKey, language, t } from "./i18n";
import { TextLine, useTyped } from "./text-field";
import { platformShortcut } from "./tooltip";

// Picked is a condition picked besides the time: a task over, a request merged, or a text Djinn reads as it is.
type Picked =
  | { kind: "item"; item: SleepItem }
  | { kind: "url"; url: string }
  | { kind: "raw"; text: string };

// untilOf is a picked condition as --until takes it.
function untilOf(p: Picked): string {
  switch (p.kind) {
    case "item":
      return p.item.until;
    case "url":
      return `merged:${p.url}`;
    case "raw":
      return p.text;
  }
}

// bare is a request's address without its scheme.
const bare = (url: string) => url.replace(/^https?:\/\//, "");

// pickedText says a picked condition in a few words: W12 is over, W45's request is merged.
function pickedText(p: Picked): string {
  switch (p.kind) {
    case "item":
      return t(
        p.item.group === "requests"
          ? "sleep_dialog.part_merged"
          : "sleep_dialog.part_over",
        { code: p.item.code },
      );
    case "url":
      return t("sleep_dialog.part_url", { url: bare(p.url) });
    case "raw":
      return t("sleep_dialog.part_raw", { text: p.text });
  }
}

// Row is a row of the search's list: what the text typed says, or an item found.
type Row =
  | { kind: "typed"; typed: Typed }
  | { kind: "raw"; text: string }
  | { kind: "item"; item: SleepItem };

const SHORTCUT_LABELS: Record<SleepShortcut["id"], TextKey> = {
  "1h": "sleep_dialog.in_1h",
  tonight: "sleep_dialog.tonight",
  tomorrow: "sleep_dialog.tomorrow",
  monday: "sleep_dialog.monday",
  "3d": "sleep_dialog.in_3d",
};

const GROUP_LABELS: Record<SleepGroup, TextKey> = {
  tasks: "sleep_dialog.group_tasks",
  azimas: "sleep_dialog.group_azimas",
  requests: "sleep_dialog.group_requests",
};

// The hours Pick… offers in a click; any other is typed in the search.
const PICK_HOURS = [9, 14, 18, 21];

// marked underlines query in text, wherever it is, whatever its case.
function marked(text: string, query: string): ReactNode {
  const q = query.trim().toLowerCase();
  if (!q) return text;
  const out: ReactNode[] = [];
  let from = 0;
  for (;;) {
    const at = text.toLowerCase().indexOf(q, from);
    if (at < 0) break;
    out.push(
      text.slice(from, at),
      <mark key={at}>{text.slice(at, at + q.length)}</mark>,
    );
    from = at + q.length;
  }
  out.push(text.slice(from));
  return out;
}

// sameText is the shape of the search's text: the list it shows follows each key.
const sameText = (text: string) => text;

// Time is the one time a question sleeps until: a shortcut, Pick…, or typed. Two times that must both come are the
// later one: the dialog keeps one.
type Time = SleepTime & { shortcut?: SleepShortcut["id"] };

export function SleepQuestionDialog({
  question,
  tasks,
  currentWishId,
  onClose,
  onSleep,
  now: givenNow,
}: {
  question: Question;
  // The tasks of its wish.
  tasks: readonly Task[];
  currentWishId: string;
  onClose: () => void;
  onSleep: (wishId: string, id: string, until: string[]) => Promise<unknown>;
  // The time the dialog opens at, for a test; the clock's otherwise.
  now?: Date;
}) {
  const [now] = useState(() => givenNow ?? new Date());
  const shortcuts = useMemo(() => sleepShortcuts(now), [now]);
  const items = useMemo(() => sleepItems(question, tasks), [question, tasks]);
  const search = useTyped(sameText);
  const field = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const listId = useId();
  const [time, setTime] = useState<Time>();
  const [picked, setPicked] = useState<Picked[]>([]);
  const [open, setOpen] = useState(true);
  const [active, setActive] = useState(0);
  const [pick, setPick] = useState<{ day?: number; hour?: number }>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const query = search.shown;
  const taken = useMemo(() => new Set(picked.map(untilOf)), [picked]);
  const rows = useMemo((): Row[] => {
    const typed = readTyped(query, now);
    const hits = searchSleep(items, typed ? "" : query, taken);
    const text = query.trim();
    if (typed) return [{ kind: "typed", typed }];
    // A text the search finds nothing for, or one that names its kind (done:W12, merged:W45), goes as it is.
    const raw: Row[] =
      text && (hits.length === 0 || /[:,]/.test(text))
        ? [{ kind: "raw", text }]
        : [];
    return [...raw, ...hits.map((item): Row => ({ kind: "item", item }))];
  }, [query, now, items, taken]);
  const current = Math.min(active, Math.max(rows.length - 1, 0));
  const until = [...picked.map(untilOf), ...(time ? [time.until] : [])];

  // The search has the focus, after the dialog gave it to its first button.
  useEffect(() => {
    field.current?.focus({ preventScroll: true });
  }, []);
  // What Djinn refused goes once what is picked changes.
  useEffect(() => setError(""), [picked, time]);
  // The active row stays in sight as the arrows move it.
  useEffect(() => {
    list.current
      ?.querySelector<HTMLElement>('[aria-selected="true"]')
      ?.scrollIntoView?.({ block: "nearest" });
  }, [current, open]);

  const clearSearch = () => {
    search.set("");
    setActive(0);
    field.current?.focus({ preventScroll: true });
  };
  const choose = (row: Row | undefined) => {
    if (!row) return;
    if (row.kind === "item")
      setPicked([...picked, { kind: "item", item: row.item }]);
    else if (row.kind === "raw")
      setPicked([...picked, { kind: "raw", text: row.text }]);
    else if (row.typed.kind === "url") {
      const url = row.typed.url;
      if (!picked.some((p) => p.kind === "url" && p.url === url))
        setPicked([...picked, { kind: "url", url }]);
    } else if (row.typed.kind === "time") {
      setTime({ at: row.typed.at, until: row.typed.until });
      setPick(undefined);
    } else return;
    clearSearch();
  };
  const choosePick = (next: { day?: number; hour?: number }) => {
    setPick(next);
    const at = pickTime(now, next.day ?? 1, next.hour);
    setTime(at);
  };

  const submit = async (event?: FormEvent) => {
    event?.preventDefault();
    if (until.length === 0 || busy) return;
    setBusy(true);
    try {
      await onSleep(currentWishId, question.id, until);
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  };

  const onFormKey = (e: KeyboardEvent<HTMLFormElement>) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      void submit();
    }
  };
  const onSearchKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) return;
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        setOpen(true);
        setActive(Math.min(current + 1, rows.length - 1));
        return;
      case "ArrowUp":
        e.preventDefault();
        setActive(Math.max(current - 1, 0));
        return;
      case "Enter":
        // Enter picks; it never sends what is half picked.
        e.preventDefault();
        if (open) choose(rows[current]);
        else setOpen(true);
        return;
      case "Escape":
        // The list closes first, the dialog at the next Escape.
        if (open) {
          e.preventDefault();
          setOpen(false);
        }
        return;
    }
  };

  // What it wakes on, in words, all of which must hold.
  const parts = [
    ...picked.map(pickedText),
    ...(time ? [whenText(time.at, now)] : []),
  ];
  const send = platformShortcut("Enter", "↵");

  let group: SleepGroup | undefined;
  const listRows = rows.map((row, index) => {
    const selected = index === current;
    const props = {
      id: `${listId}-${index}`,
      role: "option",
      "aria-selected": selected,
      className: `sleep-option${selected ? " active" : ""}`,
      // The search keeps the focus.
      onMouseDown: (e: { preventDefault: () => void }) => e.preventDefault(),
      onClick: () => choose(row),
    };
    if (row.kind === "typed") {
      const typed = row.typed;
      return (
        <div
          key="typed"
          {...props}
          aria-disabled={typed.kind === "past" || undefined}
          className={`${props.className} sleep-typed`}
        >
          <span className="sleep-option-code">
            {typed.kind === "url" ? t("sleep_dialog.request") : "⏱"}
          </span>
          <span className="sleep-option-title">
            {typed.kind === "url"
              ? t("sleep_dialog.typed_url", { url: bare(typed.url) })
              : typed.kind === "past"
                ? t("sleep_dialog.typed_past")
                : typed.delay
                  ? t("sleep_dialog.typed_delay", {
                      delay: query.trim(),
                      when: whenText(typed.at, now),
                    })
                  : t("sleep_dialog.typed_time", {
                      when: whenText(typed.at, now),
                    })}
          </span>
        </div>
      );
    }
    if (row.kind === "raw") {
      return (
        <div key="raw" {...props} className={`${props.className} sleep-typed`}>
          <span className="sleep-option-code">⏎</span>
          <span className="sleep-option-title">
            {t("sleep_dialog.typed_raw", { text: row.text })}
          </span>
        </div>
      );
    }
    const item = row.item;
    const heading = item.group !== group && (
      <div className="sleep-group" role="presentation">
        {t(GROUP_LABELS[item.group])}
      </div>
    );
    group = item.group;
    return (
      <Fragment key={item.until}>
        {heading}
        <div {...props}>
          <span className="sleep-option-code">{item.code}</span>
          <span className="sleep-option-title">
            {marked(item.title, query)}
          </span>
          <span className="sleep-option-status">{item.status}</span>
        </div>
      </Fragment>
    );
  });

  return (
    <ModalFrame
      title={t("question.sleep_dialog_title", { code: question.code })}
      eyebrow={question.text}
      onClose={onClose}
    >
      <form
        className="form-fields sleep-form"
        onSubmit={(e) => void submit(e)}
        onKeyDown={onFormKey}
      >
        <div
          className="sleep-shortcuts"
          role="group"
          aria-label={t("sleep_dialog.times")}
        >
          {shortcuts.map((s) => (
            <button
              key={s.id}
              type="button"
              className={`sleep-shortcut${time?.shortcut === s.id ? " is-pressed" : ""}`}
              aria-pressed={time?.shortcut === s.id}
              disabled={busy}
              onClick={() => {
                setPick(undefined);
                setTime(
                  time?.shortcut === s.id
                    ? undefined
                    : { ...s, shortcut: s.id },
                );
              }}
            >
              {t(SHORTCUT_LABELS[s.id])}
              <small>{whenText(s.at, now)}</small>
            </button>
          ))}
          <button
            type="button"
            className={`sleep-shortcut sleep-more${pick ? " is-pressed" : ""}`}
            aria-expanded={!!pick}
            disabled={busy}
            onClick={() => setPick(pick ? undefined : {})}
          >
            {t("sleep_dialog.pick")}
          </button>
        </div>
        {pick && (
          <div className="sleep-pick">
            <div
              className="sleep-pick-row"
              role="group"
              aria-label={t("sleep_dialog.pick_day")}
            >
              {[0, 1, 2, 3, 4, 5, 6].map((day) => {
                const d = new Date(now);
                d.setDate(d.getDate() + day);
                return (
                  <button
                    key={day}
                    type="button"
                    className={`sleep-day${pick.day === day ? " is-pressed" : ""}`}
                    aria-pressed={pick.day === day}
                    onClick={() => choosePick({ ...pick, day })}
                  >
                    {day === 0
                      ? t("sleep_dialog.day_today")
                      : day === 1
                        ? t("sleep_dialog.day_tomorrow")
                        : d.toLocaleDateString(language, {
                            weekday: "short",
                            day: "numeric",
                          })}
                  </button>
                );
              })}
            </div>
            <div
              className="sleep-pick-row"
              role="group"
              aria-label={t("sleep_dialog.pick_hour")}
            >
              {PICK_HOURS.map((hour) => (
                <button
                  key={hour}
                  type="button"
                  className={`sleep-day${pick.hour === hour ? " is-pressed" : ""}`}
                  aria-pressed={pick.hour === hour}
                  onClick={() => choosePick({ ...pick, hour })}
                >
                  {new Date(2000, 0, 1, hour).toLocaleTimeString(language, {
                    hour: "2-digit",
                    minute: "2-digit",
                  })}
                </button>
              ))}
              <span className="sleep-hint">{t("sleep_dialog.pick_hint")}</span>
            </div>
          </div>
        )}
        <div className="sleep-separator">{t("sleep_dialog.or_until")}</div>
        <div className="sleep-search">
          <Search size={14} aria-hidden="true" className="sleep-search-icon" />
          <TextLine
            fieldRef={field}
            className="sleep-search-field"
            text={search.text}
            onText={(text) => {
              search.type(text);
              setActive(0);
              setOpen(true);
            }}
            onFocus={() => setOpen(true)}
            onKeyDown={onSearchKey}
            role="combobox"
            aria-expanded={open}
            aria-controls={listId}
            aria-activedescendant={
              open && rows.length > 0 ? `${listId}-${current}` : undefined
            }
            aria-label={t("sleep_dialog.search")}
            placeholder={t("sleep_dialog.search_placeholder")}
            disabled={busy}
          />
        </div>
        {open && (rows.length > 0 || query.trim() !== "") && (
          <div className="sleep-list" id={listId} role="listbox" ref={list}>
            {rows.length > 0 ? (
              listRows
            ) : (
              <div className="sleep-group">{t("sleep_dialog.nothing")}</div>
            )}
          </div>
        )}
        {picked.length > 0 && (
          <div className="sleep-tokens">
            {picked.map((p, index) => (
              <span className="sleep-token" key={untilOf(p)}>
                {pickedText(p)}
                <button
                  type="button"
                  aria-label={t("sleep_dialog.remove", { what: pickedText(p) })}
                  onClick={() =>
                    setPicked(picked.filter((_, i) => i !== index))
                  }
                >
                  <X size={12} aria-hidden="true" />
                </button>
              </span>
            ))}
          </div>
        )}
        <p className="sleep-summary">
          {parts.length > 0 ? (
            <>
              {t("sleep_dialog.wakes_when")}{" "}
              {parts.map((part, i) => (
                <Fragment key={i}>
                  {i > 0 && ` ${t("sleep_dialog.and")} `}
                  <b>{part}</b>
                </Fragment>
              ))}
              .
            </>
          ) : (
            t("question.sleep_dialog_hint")
          )}
        </p>
        {error && <p className="login-message">{error}</p>}
        <div className="modal-footer">
          <button type="button" className="button secondary" onClick={onClose}>
            {t("common.cancel")}
          </button>
          <button
            type="submit"
            className="button accent"
            aria-keyshortcuts={send.aria}
            disabled={busy || until.length === 0}
          >
            <Moon size={14} aria-hidden="true" />
            {t("question.sleep_confirm")}
            <kbd className="key-hint" aria-hidden="true">
              {send.label}
            </kbd>
          </button>
        </div>
      </form>
    </ModalFrame>
  );
}
