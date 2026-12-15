// The Comments column beside a tilasm's frame (L08, flow A): the developer's comments on it, in the order written, the
// new one below; a sent one keeps its place, with the Djinn's reply and the tasks it made of it under it. "On the whole
// tilasm" writes one, the Comment button over a passage selected in the frame another, on that passage
// (tilasm-passages.tsx), its quote on its card, and an element aimed at a third (tilasm-margin.tsx). A later version
// finds each anchor again: a card says what changed, and one whose passage or element is gone waits under Detached, its
// quote struck, until Reattach puts a draft on a new passage or element. A click on a card's anchor shows it in the
// page; a dot of the margin opens its card. A draft is edited in place (Ctrl+Enter saves, Escape cancels) and
// deleted at once, with an Undo that stands five seconds instead of a dialog. A draft stays in Djinn's store and
// reaches no agent until its foot sends them all (decision Q29, Q77): a last comment on the whole tilasm, then Iterate
// or Launch in one click, tinted for the worker that starts, with a line that says what left. A tilasm held, as the
// server computes it, greys its buttons, and its comments when a
// task works on it or its work was launched, with a line that says why. Then each card says what became of it: sent,
// read by the Djinn (its lead event acknowledged), replied, with the state of each task the reply names. Its model is
// src/data/comments.ts.
import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  Hammer,
  Lamp,
  Pencil,
  PencilRuler,
  Plus,
  Trash2,
  X,
} from "lucide-react";
import { useEffect, useReducer, useRef, useState } from "react";

import type { Task } from "../gen/ts/plan/v1/plan_pb";
import {
  AnchorStatus,
  CommentState,
  SendChoice,
  type TilasmAnchorSchema,
  type TilasmComment,
  type TilasmHold,
  TilasmHoldReason,
  type TilasmSendRead,
  type TilasmSends,
} from "../gen/ts/plan/v1/tilasm_pb";
import { type Pick, type Placed, isPassage } from "./data/bridge";
import {
  type AnchorKind,
  NEW,
  anchorKind,
  cardState,
  cards,
  column,
  columnGroups,
  detached,
  emptyColumn,
  sendFoot,
} from "./data/comments";
import { NOTE_MAX, taskStatusText, taskTone, when } from "./data/format";
import { t } from "./i18n";
import { EmptyState } from "./empty-art";
import { StatusBadge } from "./status";
import { DictateButton } from "./dictation";
import { hasText, TextField, useTyped } from "./text-field";

// What the column asks of the store; each resolves once the drafts shown are read again.
export interface CommentWrites {
  // Stores a draft's text on a tilasm: a new one without an identifier, on the passage or the element given, or the
  // whole tilasm; an edit keeps its anchor unless one is given.
  put: (
    tilasmId: string,
    text: string,
    id?: string,
    anchor?: MessageInitShape<typeof TilasmAnchorSchema>,
  ) => Promise<void>;
  // Stores where the anchors of a tilasm's comments stand in a version.
  place: (
    tilasm: { id: string; code: string },
    version: number,
    places: { id: string; status: AnchorStatus }[],
  ) => Promise<void>;
  // Deletes a draft; it resolves to the draft deleted, for its Undo.
  remove: (comment: TilasmComment) => Promise<TilasmComment>;
  // Puts back a draft deleted.
  putBack: (comment: TilasmComment) => Promise<void>;
  // Sends every draft of a tilasm, with text as one more on the whole of it, and the choice.
  send: (tilasmId: string, choice: SendChoice, text: string) => Promise<void>;
}

// holdLine says why a tilasm takes no send for now.
export function holdLine(hold: TilasmHold): string {
  switch (hold.reason) {
    case TilasmHoldReason.REWORK:
      return t("tilasms.hold_rework", { code: hold.code });
    case TilasmHoldReason.WORK:
      return t("tilasms.hold_work", { code: hold.code });
    case TilasmHoldReason.LAUNCHED:
      return hold.send > 0
        ? t("tilasms.hold_launched_send", { send: hold.send })
        : t("tilasms.hold_launched", { code: hold.code });
    case TilasmHoldReason.SENT:
      return t("tilasms.hold_sent", { send: hold.send });
    default:
      return "";
  }
}

const anchorText = (kind: AnchorKind, label = "") =>
  kind === "passage"
    ? label || t("tilasms.comment_anchor_passage")
    : kind === "element"
      ? label || t("tilasms.comment_anchor_element")
      : t("tilasms.comment_anchor_whole");

// Quote is the passage a card is on, as the developer selected it; the one it was, under a passage that changed;
// struck, once gone.
const Quote = ({
  text,
  was = "",
}: {
  text: string;
  was?: "" | "was" | "lost";
}) => (
  <blockquote className={`tilasm-comment-quote${was ? ` ${was}` : ""}`}>
    {text}
  </blockquote>
);

export function CommentsColumn({
  tilasmId,
  drafts,
  sent = [],
  reads = [],
  tasks,
  origin,
  hold,
  sends,
  writes,
  onError,
  onClose,
  ask,
  onAsked = () => {},
  onWriting = () => {},
  placed = [],
  active = "",
  onActive = () => {},
  reattaching = "",
  onReattach = () => {},
}: {
  tilasmId: string;
  // The tilasm's code and latest version.
  code?: string;
  version?: number;
  // The tilasm's drafts, in the order written.
  drafts: readonly TilasmComment[];
  // The comments sent on it, with the Djinn's replies.
  sent?: readonly TilasmComment[];
  // The sends on it the Djinn read: their cards say so.
  reads?: readonly TilasmSendRead[];
  // The wish's tasks, by id: those a reply names, with their state.
  tasks?: ReadonlyMap<string, Task>;
  // Where its latest version comes from, said above the cards when no head of the tilasm says it.
  origin?: string;
  // Why it takes no send for now; none: it does.
  hold?: TilasmHold;
  // What Iterate and Launch do on this tilasm, as the server computes it.
  sends?: TilasmSends;
  writes: CommentWrites;
  onError: (error: unknown) => void;
  onClose: () => void;
  // A passage or an element the developer asked to comment: a new card on it, then onAsked.
  ask?: Pick;
  onAsked?: () => void;
  // What the new card being written is on, to highlight in the frame; undefined once there is none.
  onWriting?: (pick?: Pick) => void;
  // Where the frame found each anchor, and what a changed one reads now.
  placed?: readonly Placed[];
  // The card open from its dot; a click on a card's anchor makes it the one, shown in the page.
  active?: string;
  onActive?: (id: string) => void;
  // The detached draft waiting for a passage or an element; onReattach("") gives it up.
  reattaching?: string;
  onReattach?: (id: string) => void;
}) {
  const [state, dispatch] = useReducer(column, emptyColumn);
  const [busy, setBusy] = useState(false);
  const greyed = sendFoot(drafts.length, "", hold).greyed;
  const asked = useRef(onAsked);
  asked.current = onAsked;
  // A greyed column writes no comment: the passage asked for is let go.
  useEffect(() => {
    if (!ask) return;
    if (!greyed) dispatch({ type: "write", anchor: ask });
    asked.current();
  }, [ask, greyed]);
  const writing = state.editing === NEW ? state.anchor : undefined;
  // The card opened from its dot comes into sight within the column, which alone scrolls for it.
  const body = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = active && body.current?.querySelector(`#comment-${active}`);
    if (!el || !body.current) return;
    const at = el.getBoundingClientRect();
    const view = body.current.getBoundingClientRect();
    if (at.bottom > view.bottom)
      body.current.scrollTop += at.bottom - view.bottom;
    if (at.top < view.top) body.current.scrollTop -= view.top - at.top;
  }, [active]);
  const nows = new Map(placed.map((p) => [p.id, p.now ?? ""]));
  const groups = columnGroups(cards(drafts, sent));
  const told = useRef(onWriting);
  told.current = onWriting;
  useEffect(() => told.current(writing), [writing]);
  useEffect(() => () => told.current(undefined), []);
  // The Undo goes once its time is past.
  const until = state.undo?.until;
  useEffect(() => {
    if (until === undefined) return;
    const timer = setTimeout(
      () => dispatch({ type: "tick", now: Date.now() }),
      Math.max(0, until - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [until]);
  const act = (write: () => Promise<void>) => {
    setBusy(true);
    write()
      .catch(onError)
      .finally(() => setBusy(false));
  };
  // The editor gives its text as typed: a key renders not the column (W567).
  const save = (text: string) => {
    if (!state.editing || !hasText(text) || busy) return;
    const editing = state.editing;
    const id = editing === NEW ? undefined : editing;
    act(async () => {
      await writes.put(tilasmId, text, id, state.anchor);
      dispatch({ type: "saved", editing });
    });
  };
  const editor = (label: string, focus?: string) => (
    <CommentEditor
      label={label}
      text={state.text}
      focus={focus}
      busy={busy}
      onSave={save}
      onCancel={() => dispatch({ type: "cancel" })}
    />
  );
  // card is a comment as the column shows it: its anchor, where it stands in the latest version, its text; a draft's
  // actions, or a sent one's reply. A sent comment no longer changes, nor takes Reattach.
  const card = (comment: TilasmComment) => {
    const sent = comment.state === CommentState.SENT;
    const a = comment.anchor;
    const kind = anchorKind(comment);
    const lost = detached(comment);
    const changed = a?.status === AnchorStatus.CHANGED;
    const now = nows.get(comment.id) ?? "";
    return (
      <li
        key={comment.id}
        id={`comment-${comment.id}`}
        className={`tilasm-comment${sent ? " sent" : ""}${comment.id === active ? " active" : ""}`}
      >
        <div className="tilasm-comment-head">
          <span className="tilasm-code">{comment.code}</span>
          {kind === "whole" || lost ? (
            <span className="tilasm-comment-anchor">
              {anchorText(kind, a?.label)}
            </span>
          ) : (
            <button
              type="button"
              className="text-button tilasm-comment-anchor"
              title={t("tilasms.comment_show", { code: comment.code })}
              onClick={() => onActive(comment.id)}
            >
              {anchorText(kind, a?.label)}
            </button>
          )}
          <span className="tilasm-comment-state">
            {stateText(cardState(comment, reads))}
          </span>
          {!sent && state.editing !== comment.id && (
            <span className="tilasm-comment-actions">
              <button
                type="button"
                className="icon-button"
                disabled={busy || greyed}
                title={t("tilasms.comment_edit", { code: comment.code })}
                aria-label={t("tilasms.comment_edit", {
                  code: comment.code,
                })}
                onClick={() => dispatch({ type: "edit", comment })}
              >
                <Pencil size={13} />
              </button>
              <button
                type="button"
                className="icon-button"
                disabled={busy || greyed}
                title={t("tilasms.comment_delete", {
                  code: comment.code,
                })}
                aria-label={t("tilasms.comment_delete", {
                  code: comment.code,
                })}
                onClick={() =>
                  act(async () => {
                    const deleted = await writes.remove(comment);
                    dispatch({
                      type: "deleted",
                      comment: deleted,
                      now: Date.now(),
                    });
                  })
                }
              >
                <Trash2 size={13} />
              </button>
            </span>
          )}
        </div>
        {changed && kind === "passage" && now && <Quote text={now} />}
        {(changed || lost) && (
          <p className={`tilasm-comment-status${lost ? " lost" : ""}`}>
            {lost
              ? t("tilasms.anchor_lost", { version: a?.statusVersion ?? 0 })
              : kind === "element" && now
                ? t("tilasms.anchor_changed_element", {
                    version: a?.statusVersion ?? 0,
                    label: now,
                  })
                : t("tilasms.anchor_changed", {
                    version: a?.statusVersion ?? 0,
                  })}
          </p>
        )}
        {a?.exact && (
          <Quote
            text={a.exact}
            was={lost ? "lost" : changed && now ? "was" : ""}
          />
        )}
        {lost &&
          !sent &&
          (reattaching === comment.id ? (
            <div className="tilasm-reattach" role="status">
              <span>{t("tilasms.reattach_how")}</span>
              <button
                type="button"
                className="text-button"
                onClick={() => onReattach("")}
              >
                {t("tilasms.comment_cancel")}
              </button>
            </div>
          ) : (
            <button
              type="button"
              className="text-button tilasm-reattach-button"
              disabled={busy || greyed}
              title={t("tilasms.reattach_title")}
              onClick={() => onReattach(comment.id)}
            >
              {t("tilasms.reattach", { code: comment.code })}
            </button>
          ))}
        {state.editing === comment.id ? (
          editor(t("tilasms.comment_edit", { code: comment.code }))
        ) : (
          <p className="tilasm-comment-text">{comment.text}</p>
        )}
        {sent && <Reply comment={comment} tasks={tasks} />}
      </li>
    );
  };
  return (
    <aside
      className={`tilasm-comments${greyed ? " held" : ""}`}
      aria-label={t("tilasms.comments")}
    >
      <div className="tilasm-comments-head">
        <strong>{t("tilasms.comments")}</strong>
        <button
          type="button"
          className="text-button"
          disabled={busy || state.editing === NEW || greyed}
          onClick={() => dispatch({ type: "write" })}
        >
          <Plus size={13} aria-hidden="true" />
          {t("tilasms.comment_whole")}
        </button>
        <button
          type="button"
          className="icon-button"
          title={t("tilasms.comments_close")}
          aria-label={t("tilasms.comments_close")}
          onClick={onClose}
        >
          <X size={14} />
        </button>
      </div>
      <div ref={body} className="tilasm-comments-body">
        {origin && <p className="tilasm-comments-origin">{origin}</p>}
        {drafts.length === 0 && sent.length === 0 && state.editing !== NEW && (
          <EmptyState art="comments">{t("tilasms.comments_none")}</EmptyState>
        )}
        <ol className="tilasm-comment-list">
          {groups.attached.map(card)}
          {state.editing === NEW && (
            // The card stays as it takes another passage or element, with what is typed; it is focused again.
            <li key="new" className="tilasm-comment-new">
              <div className="tilasm-comment-head">
                <span className="tilasm-comment-anchor">
                  {state.anchor
                    ? anchorText(
                        isPassage(state.anchor) ? "passage" : "element",
                        state.anchor.label,
                      )
                    : t("tilasms.comment_anchor_whole")}
                </span>
              </div>
              {state.anchor && isPassage(state.anchor) && (
                <Quote text={state.anchor.exact} />
              )}
              {editor(
                !state.anchor
                  ? t("tilasms.comment_label")
                  : isPassage(state.anchor)
                    ? t("tilasms.comment_label_passage")
                    : t("tilasms.comment_label_element"),
                newKey(state.anchor),
              )}
            </li>
          )}
        </ol>
        {groups.detached.length > 0 && (
          <section
            className="tilasm-detached"
            aria-label={t("tilasms.detached")}
          >
            <h3>{t("tilasms.detached")}</h3>
            <ol className="tilasm-comment-list">{groups.detached.map(card)}</ol>
          </section>
        )}
      </div>
      {state.undo && (
        <div className="tilasm-comments-undo" role="status">
          <span>
            {t("tilasms.comment_deleted", { code: state.undo.comment.code })}
          </span>
          <button
            type="button"
            className="text-button"
            disabled={busy}
            onClick={() => {
              const comment = state.undo?.comment;
              if (!comment) return;
              act(async () => {
                await writes.putBack(comment);
                dispatch({ type: "undone" });
              });
            }}
          >
            {t("tilasms.comment_undo")}
          </button>
        </div>
      )}
      <SendBar
        drafts={drafts.length}
        hold={hold}
        sends={sends}
        send={(choice, text) => writes.send(tilasmId, choice, text)}
        onError={onError}
      />
    </aside>
  );
}

// stateText is what a card says of where its comment stands.
function stateText(state: ReturnType<typeof cardState>): string {
  switch (state.kind) {
    case "draft":
      return t("tilasms.comment_draft");
    case "sent":
      return t("tilasms.comment_sent", { send: state.send });
    case "read":
      return state.time
        ? t("tilasms.comment_read", { time: when(state.time) })
        : t("tilasms.comment_read_untimed");
    case "replied":
      return t("tilasms.comment_replied");
  }
}

// Reply is the Djinn's reply under a comment sent, with the tasks it made of the comment, each in its state.
function Reply({
  comment,
  tasks: wish,
}: {
  comment: TilasmComment;
  tasks?: ReadonlyMap<string, Task>;
}) {
  const reply = comment.reply;
  if (!reply) return null;
  const tasks = reply.taskIds.map((id) => ({ id, task: wish?.get(id) }));
  return (
    <div
      className="tilasm-comment-reply"
      role="note"
      aria-label={t("tilasms.reply_of", { code: comment.code })}
    >
      <span className="tilasm-comment-reply-head">
        {reply.author && reply.author !== "lead"
          ? t("tilasms.reply_from", { author: reply.author })
          : t("tilasms.reply_from_djinn")}
      </span>
      <p className="tilasm-comment-text">{reply.text}</p>
      {tasks.length > 0 && (
        <span className="tilasm-comment-reply-tasks">
          {t("tilasms.reply_tasks")}
          {tasks.map(({ id, task }, i) => (
            <span key={id} className="tilasm-comment-reply-task">
              {i > 0 ? ", " : " "}
              <span className="tilasm-code">
                {task?.code ?? id.slice(0, 8)}
              </span>
              {task && (
                <>
                  {" "}
                  <StatusBadge
                    tone={taskTone(task)}
                    label={taskStatusText(task)}
                  />
                </>
              )}
            </span>
          ))}
        </span>
      )}
    </div>
  );
}

// newKey names the card of a new comment by what it is on.
const newKey = (pick?: Pick) =>
  !pick
    ? ""
    : isPassage(pick)
      ? `${pick.start}-${pick.end}`
      : pick.path || pick.elementId;

// SendBar is the foot of the column: a last comment on the whole tilasm, then Iterate or Launch in one click, tinted
// for the worker that starts, with a line that says what left.
export function SendBar({
  drafts,
  hold,
  sends,
  send,
  onError,
}: {
  drafts: number;
  hold?: TilasmHold;
  sends?: TilasmSends;
  send: (choice: SendChoice, text: string) => Promise<void>;
  onError: (error: unknown) => void;
}) {
  // The text is the field's own: a key renders the bar only when it starts or stops holding something (W526).
  const area = useRef<HTMLTextAreaElement>(null);
  const typed = useTyped(hasText);
  const [sent, setSent] = useState("");
  const [busy, setBusy] = useState(false);
  const foot = sendFoot(drafts, typed.shown ? "text" : "", hold);
  const mockIterate = Boolean(sends?.iterateOption);
  const iterateTitle = mockIterate
    ? t("tilasms.iterate_mockup_title", {
        option: sends?.iterateOption ?? "",
        question: sends?.question ?? "",
      })
    : t("tilasms.iterate_title");
  const launchTitle =
    sends?.launchOption && sends.launchTitle
      ? t("tilasms.launch_plan_title", {
          option: sends.launchOption,
          question: sends.question,
          title: sends.launchTitle,
        })
      : t("tilasms.launch_title");
  const go = (choice: SendChoice) => {
    const allowed = choice === SendChoice.LAUNCH ? foot.launch : foot.iterate;
    if (!allowed || busy) return;
    const count = foot.count;
    setBusy(true);
    send(choice, typed.read())
      .then(() => {
        typed.set("");
        setSent(
          choice === SendChoice.ITERATE
            ? sends?.iterateOption
              ? t("tilasms.sent_mockup", { send: 1 })
              : t("tilasms.sent_iterate", { send: 1 })
            : sends?.launchOption && sends.question && count === 0
              ? t("tilasms.sent_answered", { question: sends.question })
              : t("tilasms.sent_launch", { send: 1 }),
        );
      })
      .catch(onError)
      .finally(() => setBusy(false));
  };
  const statusLine =
    hold && hold.reason !== TilasmHoldReason.UNSPECIFIED
      ? holdLine(hold)
      : sent;
  return (
    <div className="tilasm-send">
      {statusLine && <p className="tilasm-send-hold">{statusLine}</p>}
      <div className="dictate-row">
        <div className="note-field">
          <TextField
            fieldRef={area}
            text={typed.text}
            onText={typed.type}
            rows={2}
            maxLength={NOTE_MAX}
            aria-label={t("tilasms.send_text")}
            placeholder={t("tilasms.send_placeholder")}
            disabled={busy || foot.greyed}
          />
        </div>
        <DictateButton
          field={area}
          className="icon-button"
          disabled={busy || foot.greyed}
        />
      </div>
      <div className="tilasm-send-buttons">
        <button
          type="button"
          className={`button secondary small ${mockIterate ? "kind-mock" : "kind-lead"}`}
          title={iterateTitle}
          disabled={busy || !foot.iterate}
          onClick={() => go(SendChoice.ITERATE)}
        >
          {mockIterate ? (
            <PencilRuler size={13} aria-hidden="true" />
          ) : (
            <Lamp size={13} aria-hidden="true" />
          )}
          {mockIterate ? t("tilasms.iterate") : t("tilasms.iterate_lead")}
        </button>
        <button
          type="button"
          className="button accent small kind-work"
          title={launchTitle}
          disabled={busy || !foot.launch}
          onClick={() => go(SendChoice.LAUNCH)}
        >
          <Hammer size={13} aria-hidden="true" />
          {t("tilasms.launch")}
        </button>
      </div>
    </div>
  );
}

// CommentEditor is a card being written: its text, focused, saved by Ctrl+Enter, given up by Escape. It holds what is
// typed (W567): a key renders the editor alone, and only when Save turns on or off; the column hears the text on Save.
function CommentEditor({
  label,
  text,
  focus,
  busy,
  onSave,
  onCancel,
}: {
  label: string;
  // The text the card opens with.
  text: string;
  // Focused again when it changes: a new card that takes another passage or element.
  focus?: string;
  busy: boolean;
  onSave: (text: string) => void;
  onCancel: () => void;
}) {
  const area = useRef<HTMLTextAreaElement>(null);
  const typed = useTyped(hasText, text);
  const save = () => onSave(typed.read());
  useEffect(() => {
    const el = area.current;
    if (!el) return;
    el.focus({ preventScroll: true });
    el.setSelectionRange(el.value.length, el.value.length);
    // In sight within the column, which alone scrolls for it.
    const body = el.closest(".tilasm-comments-body");
    if (!body) return;
    const at = el.getBoundingClientRect();
    const view = body.getBoundingClientRect();
    if (at.bottom > view.bottom) body.scrollTop += at.bottom - view.bottom;
    else if (at.top < view.top) body.scrollTop -= view.top - at.top;
  }, [focus]);
  return (
    <div className="tilasm-comment-editor">
      <div className="dictate-row">
        <div className="note-field">
          <TextField
            fieldRef={area}
            text={typed.text}
            onText={typed.type}
            rows={3}
            maxLength={NOTE_MAX}
            aria-label={label}
            aria-keyshortcuts="Control+Enter Escape"
            disabled={busy}
            onKeyDown={(event) => {
              if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
                event.preventDefault();
                save();
              } else if (event.key === "Escape") {
                // Escape gives up the card, and only the card: full size stays.
                event.preventDefault();
                onCancel();
              }
            }}
          />
        </div>
        <DictateButton field={area} className="icon-button" disabled={busy} />
      </div>
      <div className="tilasm-comment-editor-foot">
        <span className="muted-text">{t("tilasms.comment_keys")}</span>
        <button
          type="button"
          className="button secondary small"
          disabled={busy}
          onClick={onCancel}
        >
          {t("tilasms.comment_cancel")}
        </button>
        <button
          type="button"
          className="button accent small"
          disabled={busy || !typed.shown}
          onClick={save}
        >
          {t("tilasms.comment_save")}
        </button>
      </div>
    </div>
  );
}

// DraftDot is the gold count of a tilasm's draft comments: they wait for the developer.
export function DraftDot({ count }: { count: number }) {
  const label = t("tilasms.drafts", { count });
  return (
    <span className="draft-dot" title={label} aria-label={label}>
      {count}
    </span>
  );
}
