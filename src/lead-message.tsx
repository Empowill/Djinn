// Writing to the lead, the Djinn in the window: the pill at the bottom centre of a wish, or of the flying carpet,
// unfolds into a box whose text goes to the one lead's terminal (LeadService.Tell), about the wish if there is one, as
// if the developer typed it there. Enter sends, Shift+Enter breaks the line, Escape folds the pill and returns focus
// to it, Cmd/Ctrl+I opens it. A click or the focus going anywhere else folds it too, so the shortcut always opens it
// focused. The draft stays with the wish, the flying carpet's with it. When the lead answers or tells a decision it
// took alone (LeadService.Say: blocks of kind reply or decided), the eye comes to the socket and speaks in a bubble
// held to the pill (Decision Q78 A, tilasm L13 v6), one sentence that fades 2 minutes after it shows (T70) unless the
// pointer rests on it. A file pasted into the box (Ctrl+V: a screenshot, a log), dropped on the box or on the folded
// pill (which opens), or chosen with the paper clip becomes a chip above the text, sent with it: the server keeps it
// in the wish and the lead's message names its path (design A of L34). The media driver of L143 prepares each first:
// an image the agents do not read (BMP, TIFF…) becomes a PNG, one larger than they read gets a copy of at most 1568
// pixels for them (the original kept), and a content already joined is said, not joined twice (its sha256).
import {
  Check,
  Clock,
  FileText,
  MessageSquare,
  Paperclip,
  Send,
  Terminal,
  X,
} from "lucide-react";
import {
  type ClipboardEvent,
  type DragEvent,
  type KeyboardEvent,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";

import type { Block } from "../gen/ts/plan/v1/plan_pb";
import { message } from "./data/client";
import { useClients, useOptionalData, useStore } from "./data/djinn";
import {
  advanceLeadSay,
  bubblePlace,
  leadSayLeftMs,
  leadSayQueue,
  leadSayShown,
  type LeadSayShown,
  readLastSent,
  readSeenIds,
  writeLastSent,
  writeSeenIds,
} from "./data/eye";
import type { WishDetail } from "./data/store";
import { EyePerch, useEyeLead, useEyeSpeaking } from "./djinn-eye";
import { t } from "./i18n";
import {
  type InstructionDraft,
  type PastedFile,
  useInstructionDraft,
} from "./instruction-draft";
import { TextField } from "./text-field";
import { platformShortcut, TooltipButton } from "./tooltip";
import { WorkspaceAction } from "./workspace-action";
import "./instruction.css";

const emptyDetails: Record<string, WishDetail> = {};
const emptyBlocks: readonly Block[] = [];

// The most files one message hands the lead, and the largest, as the server takes them (LeadServiceTellRequest).
export const maxFiles = 10;
export const maxFileBytes = 20 * 1024 * 1024;

// pastedFiles are the files a paste carries: its files, else its items of kind file (a screenshot may come as an item
// only).
export function pastedFiles(data: DataTransfer | null): File[] {
  if (!data) return [];
  const files = Array.from(data.files ?? []);
  if (files.length > 0) return files;
  for (const item of Array.from(data.items ?? [])) {
    if (item.kind !== "file") continue;
    const file = item.getAsFile();
    if (file) files.push(file);
  }
  return files;
}

// clipboardFiles reads the files the clipboard holds, other than text: WebKitGTK on GTK 3 gives the paste event of a
// screenshot no type at all (measured on 2.52, W164), and gives the image to the Clipboard API only. A file is named
// after its type: image.png.
export async function clipboardFiles(): Promise<File[]> {
  const files: File[] = [];
  try {
    for (const item of await navigator.clipboard.read()) {
      const type = item.types.find((t) => !t.startsWith("text/"));
      if (!type) continue;
      const blob = await item.getType(type);
      const [kind, sub = "bin"] = type.split("/");
      const ext = sub.split(/[+;.-]/)[0] || "bin";
      files.push(
        new File([blob], `${kind === "image" ? "image" : "file"}.${ext}`, {
          type,
        }),
      );
    }
  } catch {
    // No access to the clipboard, or nothing in it: the paste brings nothing.
  }
  return files;
}

// The image types the agents read as they are; another image the engine decodes is sent as a PNG.
export const agentImageTypes = [
  "image/png",
  "image/jpeg",
  "image/webp",
  "image/gif",
];
// The longer side, in pixels, of the copy of an image made for the agents: what they read at full detail.
export const agentSide = 1568;

// A file as prepared to be joined: a chip without its id.
export type PreparedFile = Omit<PastedFile, "id">;

// addFiles adds the files prepared to those kept, within the limits and once per content; refused says what was left
// out, and why.
export function addFiles(
  kept: readonly PastedFile[],
  added: readonly PreparedFile[],
  id: () => string,
): { files: PastedFile[]; refused: string } {
  const files = [...kept];
  const tooBig: string[] = [];
  const tooMany: string[] = [];
  const already: string[] = [];
  for (const prepared of added) {
    const { file, sha } = prepared;
    if (file.size > maxFileBytes) tooBig.push(fileName(file));
    else if (sha && files.some((f) => f.sha === sha))
      already.push(fileName(file));
    else if (files.length >= maxFiles) tooMany.push(fileName(file));
    else files.push({ ...prepared, id: id() });
  }
  const refused: string[] = [];
  if (tooBig.length > 0)
    refused.push(
      t("lead_message.file_too_big", {
        max: maxFileBytes / 1024 / 1024,
        names: tooBig.join(", "),
      }),
    );
  if (tooMany.length > 0)
    refused.push(
      t("lead_message.files_too_many", {
        max: maxFiles,
        names: tooMany.join(", "),
      }),
    );
  if (already.length > 0)
    refused.push(t("lead_message.file_already", { names: already.join(", ") }));
  return { files, refused: refused.join(" ") };
}

// fileName is how a chip names a file; a screenshot may come with none.
export function fileName(file: File): string {
  return file.name || "image";
}

// sizeText is a size in bytes as a person reads it, as the lead's message says it: 512 B, 240 KB, 3.4 MB.
export function sizeText(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

// agentSize is the size of the copy of a width by height image made for the agents, its longer side agentSide; none
// when the image is no larger.
export function agentSize(
  width: number,
  height: number,
): { width: number; height: number } | undefined {
  const scale = agentSide / Math.max(width, height);
  if (!(scale < 1)) return;
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  };
}

// pngName is name with the extension .png: an image converted.
export function pngName(name: string): string {
  return `${name.replace(/\.[^./\\]*$/, "")}.png`;
}

// draggedKinds counts the files a drag carries, images and others, as far as the engine tells them before the drop.
export function draggedKinds(data: DataTransfer | null): {
  images: number;
  files: number;
} {
  let images = 0;
  let files = 0;
  for (const item of Array.from(data?.items ?? [])) {
    if (item.kind !== "file") continue;
    if (item.type.startsWith("image/")) images++;
    else files++;
  }
  return { images, files };
}

// sha256 is the hexadecimal sha256 of a file's content; "" when the page has no digest (not a secure context).
async function sha256(file: Blob): Promise<string> {
  try {
    const digest = await crypto.subtle.digest(
      "SHA-256",
      await file.arrayBuffer(),
    );
    return Array.from(new Uint8Array(digest), (b) =>
      b.toString(16).padStart(2, "0"),
    ).join("");
  } catch {
    return "";
  }
}

// drawn is the bitmap drawn at width by height, as a PNG; none when the engine cannot.
async function drawn(
  bitmap: ImageBitmap,
  width: number,
  height: number,
): Promise<Blob | null> {
  const canvas = document.createElement("canvas");
  canvas.width = width;
  canvas.height = height;
  canvas.getContext("2d")?.drawImage(bitmap, 0, 0, width, height);
  return new Promise((resolve) => canvas.toBlob(resolve, "image/png"));
}

// prepareFile prepares a file to be joined. An image the engine reads gets a thumbnail (a data URL: the page's policy
// takes no blob: image) and its size in pixels, becomes a PNG when the agents do not read its type, and gets a copy
// for them when it is larger than they read; an image it cannot read goes as it is, with a plain chip.
export async function prepareFile(file: File): Promise<PreparedFile> {
  const out: PreparedFile = { file };
  if (file.type.startsWith("image/") && file.type !== "image/svg+xml") {
    try {
      const bitmap = await createImageBitmap(file);
      try {
        const { width, height } = bitmap;
        if (!agentImageTypes.includes(file.type)) {
          const png = await drawn(bitmap, width, height);
          if (png)
            out.file = new File([png], pngName(fileName(file)), {
              type: "image/png",
            });
        }
        out.width = width;
        out.height = height;
        out.dims = `${width}\u00d7${height}`;
        const side = 64;
        const scale = Math.min(1, side / Math.max(width, height));
        const canvas = document.createElement("canvas");
        canvas.width = Math.max(1, Math.round(width * scale));
        canvas.height = Math.max(1, Math.round(height * scale));
        canvas
          .getContext("2d")
          ?.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
        out.thumb = canvas.toDataURL("image/png");
        const small = agentSize(width, height);
        if (small) {
          const png = await drawn(bitmap, small.width, small.height);
          if (png) out.agent = new Uint8Array(await png.arrayBuffer());
        }
      } finally {
        bitmap.close();
      }
    } catch {
      // An image the engine does not read: sent as it is, with a plain chip.
    }
  }
  out.sha = await sha256(out.file);
  return out;
}

let fileIds = 0;
const nextFileId = () => `f${++fileIds}`;

// keepFiles prepares the files added, one at a time after those added before (the draft's after), joins them to the
// draft and says what it left out. One too large, or past the places left, is left out unread: a drop of many images
// decodes no more than it joins. added may still be read (the clipboard): a send waits for it all the same.
function keepFiles(
  draft: {
    get: () => InstructionDraft;
    set: (patch: Partial<InstructionDraft>) => void;
    after: (work: () => Promise<void>) => Promise<void>;
  },
  added: readonly File[] | Promise<readonly File[]>,
) {
  return draft.after(async () => {
    const files = await added;
    if (files.length === 0) return;
    const prepared: PreparedFile[] = [];
    for (const file of files) {
      const full =
        addFiles(draft.get().files, prepared, () => "").files.length >=
        maxFiles;
      prepared.push(
        full || file.size > maxFileBytes ? { file } : await prepareFile(file),
      );
    }
    const { files: kept, refused } = addFiles(
      draft.get().files,
      prepared,
      nextFileId,
    );
    draft.set({ files: kept, error: refused, notice: "" });
  });
}

export function LeadMessage({
  wishId = "",
  stopped,
  onResume,
}: {
  // The wish the text is about; none on the flying carpet.
  wishId?: string;
  // No lead, or it ended or could not start: the pill offers to start it, as Lead does, before its text can reach it.
  stopped: boolean;
  onResume: () => Promise<unknown>;
}) {
  const clients = useClients();
  const store = useStore();
  const { draft, state } = useInstructionDraft(store, wishId);
  const [open, setOpen] = useState(false);
  // Files dragged over the pill: how many images and other files, while they are; none otherwise.
  const [dragged, setDragged] = useState<
    { images: number; files: number } | undefined
  >();
  const picker = useRef<HTMLInputElement>(null);
  const [resuming, setResuming] = useState(false);
  // A resume may focus the lead's terminal on its way; the box takes the focus back after it, so it stays open.
  const resumingNow = useRef(false);
  // The last text was refused, the lead not running in its terminal: the pill offers to start it too.
  const [refused, setRefused] = useState(false);
  const offline = stopped || refused;
  useEyeLead(offline);
  const details = useOptionalData((s) => s.details, emptyDetails);
  const blocks = useMemo(() => {
    if (wishId) return details[wishId]?.blocks ?? emptyBlocks;
    const all: Block[] = [];
    for (const d of Object.values(details)) {
      for (const b of d.blocks) all.push(b);
    }
    return all;
  }, [details, wishId]);
  const [seen, setSeen] = useState<Set<string>>(() => readSeenIds());
  const [lastSent, setLastSent] = useState<string>(() => readLastSent(wishId));
  useEffect(() => {
    setLastSent(readLastSent(wishId));
  }, [wishId]);
  const queue = useMemo(() => leadSayQueue(blocks, seen), [blocks, seen]);
  const current = queue[0];
  useEyeSpeaking(queue.length > 0);
  const [bubbleOpen, setBubbleOpen] = useState(false);
  // The front message fades, seen, 2 minutes after it shows; the pointer on the bubble holds it while it is read.
  const [shown, setShown] = useState<LeadSayShown | undefined>();
  const [hovered, setHovered] = useState(false);
  const frontId = current?.id;
  useEffect(() => {
    setShown((prev) => leadSayShown(frontId, prev, Date.now()));
  }, [frontId]);
  useEffect(() => {
    if (!shown || shown.id !== frontId || hovered) return;
    const timer = setTimeout(
      () => {
        const next = new Set(seen);
        next.add(shown.id);
        setSeen(next);
        writeSeenIds(next);
      },
      leadSayLeftMs(shown, Date.now()),
    );
    return () => clearTimeout(timer);
  }, [shown, frontId, hovered, seen]);
  const hoverTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const anchor = useRef<HTMLDivElement>(null);
  const [roomLeft, setRoomLeft] = useState(1024);
  const box = useRef<HTMLTextAreaElement>(null);
  const root = useRef<HTMLDivElement>(null);
  const restoreFocus = useRef(false);
  const id = useId();
  const mounted = useRef(true);
  const shortcut = platformShortcut("I");
  const pasteShortcut = platformShortcut("V");
  const placeholder = wishId
    ? t("lead_message.placeholder")
    : t("plan.write_placeholder");
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      if (hoverTimer.current) clearTimeout(hoverTimer.current);
    };
  }, []);
  useLayoutEffect(() => {
    if (!current) {
      setBubbleOpen(false);
      setHovered(false);
      return;
    }
    const measure = () => {
      const rect = anchor.current?.getBoundingClientRect();
      if (rect && rect.width > 0) setRoomLeft(rect.left - 24);
    };
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, [current, open]);
  useEffect(() => {
    if (open) {
      box.current?.focus({ preventScroll: true });
      return;
    }
    if (!restoreFocus.current) return;
    restoreFocus.current = false;
    const frame = window.requestAnimationFrame(() =>
      document.getElementById(`${id}-toggle`)?.focus({ preventScroll: true }),
    );
    return () => window.cancelAnimationFrame(frame);
  }, [open, wishId, id]);
  // The box is not controlled (TextField): a key goes to the draft (draft.type), which renders nothing (W472, L50:
  // under load each render and layout of a key cost 3 to 5 times their time). It is fitted when it opens, on another
  // wish, and at the frame after keys; a text the draft changes itself (cleared once sent) is written in it.
  useEffect(() => {
    const keys = (event: globalThis.KeyboardEvent) => {
      if (
        event.defaultPrevented ||
        event.repeat ||
        event.isComposing ||
        event.altKey ||
        event.shiftKey ||
        !(event.metaKey || event.ctrlKey) ||
        event.key.toLowerCase() !== "i"
      )
        return;
      if (document.querySelector(".modal-backdrop")) return;
      if (event.target instanceof HTMLElement) {
        if (
          event.target.isContentEditable ||
          event.target.matches(
            "input, textarea, select, [contenteditable='true']",
          ) ||
          event.target.closest(".xterm")
        )
          return;
      }
      event.preventDefault();
      setOpen(true);
      box.current?.focus({ preventScroll: true });
    };
    window.addEventListener("keydown", keys);
    return () => window.removeEventListener("keydown", keys);
  }, []);
  // Focus out folds the box, the focus left where it went: a press or a focus outside the pill, not the window losing
  // the focus to another application.
  useEffect(() => {
    if (!open) return;
    const away = (event: Event) => {
      if (resumingNow.current) return;
      const target = event.target;
      if (target instanceof Node && root.current?.contains(target)) return;
      setOpen(false);
    };
    document.addEventListener("pointerdown", away, true);
    document.addEventListener("focusin", away, true);
    return () => {
      document.removeEventListener("pointerdown", away, true);
      document.removeEventListener("focusin", away, true);
    };
  }, [open]);
  useEffect(() => {
    if (!state.notice) return;
    const notice = state.notice;
    const timer = setTimeout(() => {
      if (draft.get().notice === notice) draft.set({ notice: "" });
    }, 4000);
    return () => clearTimeout(timer);
  }, [draft, state.notice]);

  const close = () => {
    restoreFocus.current = true;
    setOpen(false);
  };
  const send = async () => {
    // Synchronous lock, so Enter followed at once by a click sends the text once.
    const text = draft.begin();
    if (text === undefined) return;
    try {
      // A file still being prepared, a screenshot pasted just before Enter, goes with the text.
      await draft.settled();
      const pasted = draft.get().files;
      if (!text && pasted.length === 0) return;
      const files = await Promise.all(
        pasted.map(async ({ file, agent, width, height }) => ({
          name: file.name,
          type: file.type,
          data: new Uint8Array(await file.arrayBuffer()),
          agent,
          width: width ?? 0,
          height: height ?? 0,
        })),
      );
      const { waiting } = await clients.lead.tell({ text, wishId, files });
      const said = text || pasted.map((p) => fileName(p.file)).join(", ");
      writeLastSent(wishId, said);
      setLastSent(said.replace(/\s+/g, " ").trim());
      draft.set({ text: "", files: [], notice: waiting ? "waiting" : "sent" });
      setRefused(false);
    } catch (error) {
      // Said in the pill, by the text it concerns: no toast besides.
      draft.set({ error: message(error) });
      setRefused(true);
    } finally {
      draft.set({ busy: false });
      if (mounted.current) box.current?.focus();
    }
  };
  const resume = async () => {
    if (resuming) return;
    setResuming(true);
    resumingNow.current = true;
    try {
      await onResume();
      draft.set({ error: "" });
      setRefused(false);
    } catch {
      // Lead's own toast says why it could not start, as from the header's Lead.
    } finally {
      resumingNow.current = false;
      if (mounted.current) {
        setResuming(false);
        box.current?.focus();
      }
    }
  };
  // A paste that carries files keeps them as chips; a paste of text alone goes in the box as usual.
  const paste = (event: ClipboardEvent<HTMLTextAreaElement>) => {
    if (state.busy) return;
    const files = pastedFiles(event.clipboardData);
    if (files.length > 0) {
      event.preventDefault();
      void keepFiles(draft, files);
      return;
    }
    // A paste that carries no type at all is a screenshot in WebKitGTK: read it from the clipboard, while the paste
    // still allows it.
    if (
      (event.clipboardData?.types.length ?? 0) > 0 ||
      !navigator.clipboard?.read
    )
      return;
    void keepFiles(
      draft,
      clipboardFiles().then((read) => (mounted.current ? read : [])),
    );
  };
  // Files dragged over the pill open it, and a veil over the box says what a drop joins; a drag of anything else
  // (text, a link) is left to the box.
  const dragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!event.dataTransfer?.types.includes("Files")) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = state.busy ? "none" : "copy";
    if (!open) setOpen(true);
    if (!dragged) setDragged(draggedKinds(event.dataTransfer));
  };
  const dragLeave = (event: DragEvent<HTMLDivElement>) => {
    if (!event.currentTarget.contains(event.relatedTarget as Node | null))
      setDragged(undefined);
  };
  const drop = (event: DragEvent<HTMLDivElement>) => {
    if (!event.dataTransfer?.types.includes("Files")) return;
    event.preventDefault();
    setDragged(undefined);
    const files = Array.from(event.dataTransfer.files ?? []);
    if (files.length > 0 && !state.busy) void keepFiles(draft, files);
    box.current?.focus({ preventScroll: true });
  };
  // A drag that ends anywhere else leaves no veil.
  useEffect(() => {
    if (!dragged) return;
    const end = () => setDragged(undefined);
    window.addEventListener("dragend", end);
    window.addEventListener("drop", end);
    return () => {
      window.removeEventListener("dragend", end);
      window.removeEventListener("drop", end);
    };
  }, [dragged]);
  const removeFile = (id: string) => {
    draft.set({ files: draft.get().files.filter((f) => f.id !== id) });
    box.current?.focus({ preventScroll: true });
  };
  const keys = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      close();
    } else if (
      event.key === "Enter" &&
      !event.shiftKey &&
      !event.nativeEvent.isComposing
    ) {
      event.preventDefault();
      void send();
    }
  };
  const place = bubblePlace(open, roomLeft);
  const isDecided = current?.kind.toLowerCase() === "decided";
  const draggedText = dragged
    ? [
        dragged.images > 0
          ? t("lead_message.drop_images", { count: dragged.images })
          : "",
        dragged.files > 0
          ? t("lead_message.drop_files", { count: dragged.files })
          : "",
      ]
        .filter(Boolean)
        .join(" \u00b7 ")
    : "";
  return (
    <div
      className="lead-message"
      ref={root}
      data-eye-place=""
      onDragEnter={dragOver}
      onDragOver={dragOver}
      onDragLeave={dragLeave}
      onDrop={drop}
    >
      <div className="lead-message-anchor" ref={anchor}>
        {current && (
          <div
            className={`lead-bubble ${place === "side" ? "is-side" : "is-above"}${bubbleOpen ? " is-open" : ""}`}
            role="status"
            aria-live="polite"
            onMouseDown={(event) => event.preventDefault()}
            onMouseEnter={() => {
              setHovered(true);
              if (hoverTimer.current) clearTimeout(hoverTimer.current);
              hoverTimer.current = setTimeout(() => setBubbleOpen(true), 150);
            }}
            onMouseLeave={() => {
              setHovered(false);
              if (hoverTimer.current) clearTimeout(hoverTimer.current);
              hoverTimer.current = setTimeout(() => setBubbleOpen(false), 300);
            }}
            onClick={() => {
              if (hoverTimer.current) clearTimeout(hoverTimer.current);
              const next = advanceLeadSay(queue, seen);
              setSeen(next.seen);
              writeSeenIds(next.seen);
              if (!next.next) setBubbleOpen(false);
            }}
          >
            <div className="lead-bubble-head">
              <span className="lead-bubble-kind">
                {isDecided
                  ? t("lead_message.decided")
                  : t("lead_message.reply")}
              </span>
              {queue.length > 1 && (
                <span className="lead-bubble-count">1 / {queue.length}</span>
              )}
            </div>
            {!isDecided && lastSent && (
              <div className="lead-bubble-quote">
                {t("lead_message.in_reply_to", { text: lastSent })}
              </div>
            )}
            <div className="lead-bubble-text">{current.content?.trim()}</div>
          </div>
        )}
        <WorkspaceAction
          tone="secondary"
          expanded={open}
          className="workspace-action-lead"
          perch={
            // The socket on the pill's left, a porthole of the seal's emerald: its icon at rest, the eye when it listens,
            // behind two halves that part for it (djinn-eye.css). The whole pill is the eye's place: folded or open, the
            // focus in it brings the eye to the socket.
            <span className="lead-socket">
              <EyePerch name="pill" opens />
              <span className="lead-socket-upper" />
              <span className="lead-socket-lower" />
              <MessageSquare size={14} aria-hidden="true" />
              <span className="lead-socket-ring" />
            </span>
          }
        >
          {open ? (
            <div
              id={`${id}-panel`}
              className="lead-message-panel workspace-action-editor-shell"
              role="dialog"
              aria-label={t("lead_message.title")}
              onKeyDown={(event) => {
                if (event.key !== "Escape") return;
                event.preventDefault();
                event.stopPropagation();
                close();
              }}
            >
              {dragged && (
                <div className="lead-drop" aria-hidden="true">
                  <span className="lead-drop-title">
                    {t("lead_message.drop")}
                  </span>
                  {draggedText && (
                    <span className="lead-drop-kinds">{draggedText}</span>
                  )}
                </div>
              )}
              <form
                className={`workspace-action-editor ${offline ? "" : "is-running"}${state.files.length > 0 ? " has-files" : ""}`}
                onSubmit={(event) => {
                  event.preventDefault();
                  void send();
                }}
              >
                {offline && (
                  <TooltipButton
                    className="workspace-action-leading"
                    disabled={resuming}
                    onClick={() => void resume()}
                    label={t("lead_message.resume")}
                  >
                    <Terminal size={13} aria-hidden="true" />
                  </TooltipButton>
                )}
                {state.files.length > 0 && (
                  <ul
                    className="lead-files"
                    aria-label={t("lead_message.files")}
                  >
                    {state.files.map((pasted) => (
                      <li key={pasted.id} className="lead-file">
                        {pasted.thumb ? (
                          <img
                            className="lead-file-thumb"
                            src={pasted.thumb}
                            alt=""
                          />
                        ) : (
                          <span className="lead-file-thumb">
                            <FileText size={14} aria-hidden="true" />
                          </span>
                        )}
                        <span className="lead-file-text">
                          <span
                            className="lead-file-name"
                            title={fileName(pasted.file)}
                          >
                            {fileName(pasted.file)}
                          </span>
                          <span className="lead-file-size">
                            {pasted.dims ? `${pasted.dims} \u00b7 ` : ""}
                            {sizeText(pasted.file.size)}
                          </span>
                        </span>
                        <TooltipButton
                          className="lead-file-remove"
                          disabled={state.busy}
                          onClick={() => removeFile(pasted.id)}
                          label={t("lead_message.file_remove", {
                            name: fileName(pasted.file),
                          })}
                        >
                          <X size={12} aria-hidden="true" />
                        </TooltipButton>
                      </li>
                    ))}
                    <li className="lead-files-count">
                      {t("lead_message.files_count", {
                        count: state.files.length,
                        max: maxFiles,
                        size: maxFileBytes / 1024 / 1024,
                      })}
                    </li>
                  </ul>
                )}
                <label
                  htmlFor={`${id}-input`}
                  className="workspace-action-sr-only"
                >
                  {placeholder}
                </label>
                <TextField
                  key={wishId}
                  id={`${id}-input`}
                  fieldRef={box}
                  rows={1}
                  text={state.text}
                  onText={(text) => draft.type(text)}
                  fitKey={wishId}
                  fit={open}
                  onKeyDown={keys}
                  onPaste={paste}
                  placeholder={placeholder}
                  aria-invalid={!!state.error}
                  aria-describedby={
                    state.error
                      ? `${id}-error`
                      : state.notice
                        ? `${id}-notice`
                        : undefined
                  }
                  readOnly={state.busy}
                />
                {state.error && (
                  <p
                    id={`${id}-error`}
                    className="instruction-error workspace-action-feedback"
                    role="alert"
                  >
                    {state.error}
                  </p>
                )}
                {state.notice && (
                  <span
                    id={`${id}-notice`}
                    className={`lead-message-sent workspace-action-feedback ${state.notice}`}
                    role="status"
                  >
                    {state.notice === "waiting" ? (
                      <Clock size={12} aria-hidden="true" />
                    ) : (
                      <Check size={12} aria-hidden="true" />
                    )}
                    {state.notice === "waiting"
                      ? t("lead_message.waiting")
                      : t("lead_message.sent")}
                  </span>
                )}
                <input
                  ref={picker}
                  type="file"
                  multiple
                  hidden
                  tabIndex={-1}
                  aria-label={t("lead_message.attach")}
                  onChange={(event) => {
                    const files = Array.from(event.target.files ?? []);
                    event.target.value = "";
                    if (files.length > 0) void keepFiles(draft, files);
                    box.current?.focus({ preventScroll: true });
                  }}
                />
                <TooltipButton
                  className="workspace-action-attach"
                  disabled={state.busy || state.files.length >= maxFiles}
                  onClick={() => picker.current?.click()}
                  label={t("lead_message.attach")}
                  tooltip={t("lead_message.attach_hint", {
                    max: maxFiles,
                    size: maxFileBytes / 1024 / 1024,
                  })}
                >
                  <Paperclip size={14} aria-hidden="true" />
                </TooltipButton>
                <TooltipButton
                  type="submit"
                  className="workspace-action-send"
                  disabled={
                    state.busy ||
                    (!state.text.trim() && state.files.length === 0)
                  }
                  label={t("lead_message.send")}
                  tooltip={`${t("lead_message.hint")} \u00b7 ${t("lead_message.paste_hint", { paste: pasteShortcut.label })}`}
                >
                  <Send size={14} aria-hidden="true" />
                </TooltipButton>
                <TooltipButton
                  className="workspace-action-close"
                  onClick={close}
                  label={t("lead_message.close")}
                >
                  <X size={13} aria-hidden="true" />
                </TooltipButton>
              </form>
            </div>
          ) : (
            <TooltipButton
              id={`${id}-toggle`}
              className="workspace-action-control"
              onClick={() => setOpen(true)}
              label={t("lead_message.open")}
              tooltip=""
              shortcut={shortcut.label}
              aria-keyshortcuts={shortcut.aria}
              aria-expanded={false}
              aria-controls={`${id}-panel`}
            >
              <span>{t("lead_message.open")}</span>
            </TooltipButton>
          )}
        </WorkspaceAction>
      </div>
    </div>
  );
}
