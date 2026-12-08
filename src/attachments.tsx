// The files the developer joins to what they write to the lead, in one place for the two boxes that take them: the
// message to the Djinn (lead-message.tsx, LeadService.Tell) and the note of an answer (wish-question.tsx,
// QuestionService.Answer). A file pasted (Ctrl+V: a screenshot, a log), dropped on the box or chosen with the paper
// clip becomes a chip above the text, sent with it: the server keeps it in the wish (plan.KeepFiles) and the lead reads
// its path (design A of L34). The media driver of L143 prepares each first: an image the agents do not read (BMP,
// TIFF…) becomes a PNG, one larger than they read gets a copy of at most 1568 pixels for them (the original kept), and
// a content already joined is said, not joined twice (its sha256).
import type { MessageInitShape } from "@bufbuild/protobuf";
import { FileText, Paperclip, X } from "lucide-react";
import {
  type ClipboardEvent,
  type DragEvent,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";

import type { LeadFileSchema } from "../gen/ts/plan/v1/plan_pb";
import { t } from "./i18n";
import { TooltipButton } from "./tooltip";
import "./attachments.css";

// A file joined: the file (an image the agents do not read made a PNG), the sha256 of its content, and for an image a
// small thumbnail (a data URL), its size in pixels, and the same image made smaller for the agents when it is larger
// than they read.
export interface PastedFile {
  id: string;
  file: File;
  sha?: string;
  thumb?: string;
  dims?: string;
  width?: number;
  height?: number;
  agent?: Uint8Array;
}

// What keeps the files joined to a text: the files, how to join more (with what was left out, said), and the queue
// that prepares them one at a time (createQueue's after).
export interface FileHolder {
  files: () => readonly PastedFile[];
  join: (files: PastedFile[], refused: string) => void;
  after: (work: () => Promise<void>) => Promise<void>;
}

// createQueue runs the work of preparing files one after the other: after queues one, settled waits for all, those
// queued meanwhile too, and preparing says how many are not done (a send of a blank text waits for them).
export function createQueue() {
  let queued: Promise<void> = Promise.resolve();
  let preparing = 0;
  return {
    after(work: () => Promise<void>): Promise<void> {
      preparing++;
      const run = queued.then(work).finally(() => {
        preparing--;
      });
      queued = run.catch(() => {});
      return run;
    },
    async settled() {
      for (let last: Promise<void> | undefined; last !== queued;) {
        last = queued;
        await last;
      }
    },
    preparing: () => preparing,
  };
}

// The most files one message or answer hands the lead, and the largest, as the server takes them
// (LeadServiceTellRequest, QuestionServiceAnswerRequest).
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

// keepFiles prepares the files added, one at a time after those added before (the holder's after), joins them to
// the holder's and says what it left out. One too large, or past the places left, is left out unread: a drop of many
// images decodes no more than it joins. added may still be read (the clipboard): a send waits for it all the same.
export function keepFiles(
  holder: FileHolder,
  added: readonly File[] | Promise<readonly File[]>,
) {
  return holder.after(async () => {
    const files = await added;
    if (files.length === 0) return;
    const prepared: PreparedFile[] = [];
    for (const file of files) {
      const full =
        addFiles(holder.files(), prepared, () => "").files.length >= maxFiles;
      prepared.push(
        full || file.size > maxFileBytes ? { file } : await prepareFile(file),
      );
    }
    const { files: kept, refused } = addFiles(
      holder.files(),
      prepared,
      nextFileId,
    );
    holder.join(kept, refused);
  });
}

// A file as a request to the lead takes it (LeadFile): its bytes, its copy for the agents and its pixels.
export type LeadFileInit = MessageInitShape<typeof LeadFileSchema>;

// leadFiles reads the files joined into the request's files.
export function leadFiles(
  joined: readonly PastedFile[],
): Promise<LeadFileInit[]> {
  return Promise.all(
    joined.map(async ({ file, agent, width, height }) => ({
      name: file.name,
      type: file.type,
      data: new Uint8Array(await file.arrayBuffer()),
      agent,
      width: width ?? 0,
      height: height ?? 0,
    })),
  );
}

// pasteFiles keeps the files a paste carries (keep) and says it took the paste; a paste of text alone is the box's.
// A paste that carries no type at all is a screenshot in WebKitGTK: it is read from the clipboard, while the paste
// still allows it, and kept unless the box is gone by then (live).
export function pasteFiles(
  event: ClipboardEvent<HTMLElement>,
  keep: (files: readonly File[] | Promise<readonly File[]>) => void,
  live: () => boolean,
): boolean {
  const files = pastedFiles(event.clipboardData);
  if (files.length > 0) {
    event.preventDefault();
    keep(files);
    return true;
  }
  if (
    (event.clipboardData?.types.length ?? 0) > 0 ||
    !navigator.clipboard?.read
  )
    return false;
  keep(clipboardFiles().then((read) => (live() ? read : [])));
  return true;
}

// The files a drag carries, images and others, while they are over the box.
export type Dragged = { images: number; files: number };

// useFileDrop takes files dropped on an element: over it, dragged says what a drop joins, for a veil (DropVeil); a
// drag of anything else (text, a link) is left to the element. onOver runs as files come over (the pill opens).
export function useFileDrop({
  busy,
  onFiles,
  onOver,
}: {
  busy: boolean;
  onFiles: (files: File[]) => void;
  onOver?: () => void;
}) {
  const [dragged, setDragged] = useState<Dragged | undefined>();
  const over = (event: DragEvent<HTMLElement>) => {
    if (!event.dataTransfer?.types.includes("Files")) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = busy ? "none" : "copy";
    onOver?.();
    if (!dragged) setDragged(draggedKinds(event.dataTransfer));
  };
  const leave = (event: DragEvent<HTMLElement>) => {
    if (!event.currentTarget.contains(event.relatedTarget as Node | null))
      setDragged(undefined);
  };
  const drop = (event: DragEvent<HTMLElement>) => {
    if (!event.dataTransfer?.types.includes("Files")) return;
    event.preventDefault();
    setDragged(undefined);
    const files = Array.from(event.dataTransfer.files ?? []);
    if (files.length > 0 && !busy) onFiles(files);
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
  return {
    dragged,
    handlers: {
      onDragEnter: over,
      onDragOver: over,
      onDragLeave: leave,
      onDrop: drop,
    },
  };
}

// DropVeil covers the box while files are dragged over it, saying how many images and files a drop joins.
export function DropVeil({ dragged }: { dragged?: Dragged }) {
  if (!dragged) return null;
  const kinds = [
    dragged.images > 0
      ? t("lead_message.drop_images", { count: dragged.images })
      : "",
    dragged.files > 0
      ? t("lead_message.drop_files", { count: dragged.files })
      : "",
  ]
    .filter(Boolean)
    .join(" \u00b7 ");
  return (
    <div className="lead-drop" aria-hidden="true">
      <span className="lead-drop-title">{t("lead_message.drop")}</span>
      {kinds && <span className="lead-drop-kinds">{kinds}</span>}
    </div>
  );
}

// FileChips are the files joined, a chip each (a thumbnail, the name, the pixels and size, a button that removes
// it), then how many of the most a text takes; nothing without a file.
export function FileChips({
  files,
  busy,
  label,
  onRemove,
}: {
  files: readonly PastedFile[];
  busy: boolean;
  label: string;
  onRemove: (id: string) => void;
}) {
  if (files.length === 0) return null;
  return (
    <ul className="lead-files" aria-label={label}>
      {files.map((pasted) => (
        <li key={pasted.id} className="lead-file">
          {pasted.thumb ? (
            <img className="lead-file-thumb" src={pasted.thumb} alt="" />
          ) : (
            <span className="lead-file-thumb">
              <FileText size={14} aria-hidden="true" />
            </span>
          )}
          <span className="lead-file-text">
            <span className="lead-file-name" title={fileName(pasted.file)}>
              {fileName(pasted.file)}
            </span>
            <span className="lead-file-size">
              {pasted.dims ? `${pasted.dims} \u00b7 ` : ""}
              {sizeText(pasted.file.size)}
            </span>
          </span>
          <TooltipButton
            className="lead-file-remove"
            disabled={busy}
            onClick={() => onRemove(pasted.id)}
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
          count: files.length,
          max: maxFiles,
          size: maxFileBytes / 1024 / 1024,
        })}
      </li>
    </ul>
  );
}

// AttachButton is the paper clip that chooses files to join, with the hidden picker it opens.
export function AttachButton({
  className,
  disabled,
  onFiles,
}: {
  className: string;
  disabled: boolean;
  onFiles: (files: File[]) => void;
}) {
  const picker = useRef<HTMLInputElement>(null);
  return (
    <>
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
          onFiles(files);
        }}
      />
      <TooltipButton
        className={className}
        disabled={disabled}
        onClick={() => picker.current?.click()}
        label={t("lead_message.attach")}
        tooltip={t("lead_message.attach_hint", {
          max: maxFiles,
          size: maxFileBytes / 1024 / 1024,
        })}
      >
        <Paperclip size={14} aria-hidden="true" />
      </TooltipButton>
    </>
  );
}

// Attachments are the files joined to a text of their own, the note of an answer: the files, what was left out, and
// the queue that prepares them.
export interface Attachments {
  files: readonly PastedFile[];
  error: string;
}

const none: Attachments = { files: [], error: "" };

// createAttachments keeps the files joined to a text (a FileHolder), for a component to follow
// (useSyncExternalStore): keep joins more, remove takes one out, clear empties it once sent. It starts on files, those
// of a text sent that did not go (a refused answer), or none.
export function createAttachments(files: readonly PastedFile[] = []) {
  let state = files.length ? { ...none, files } : none;
  const listeners = new Set<() => void>();
  const queue = createQueue();
  const set = (patch: Partial<Attachments>) => {
    state = { ...state, ...patch };
    for (const listener of listeners) listener();
  };
  const holder: FileHolder = {
    files: () => state.files,
    join: (files, refused) => set({ files, error: refused }),
    after: queue.after,
  };
  return {
    get: () => state,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    keep: (added: readonly File[] | Promise<readonly File[]>) =>
      keepFiles(holder, added),
    remove: (id: string) =>
      set({ files: state.files.filter((f) => f.id !== id), error: "" }),
    clear: () => set(none),
    settled: queue.settled,
    preparing: queue.preparing,
  };
}

// useAttachments keeps the files joined to a component's text, as long as it lives, starting on files.
export function useAttachments(files?: readonly PastedFile[]) {
  const [attachments] = useState(() => createAttachments(files));
  const state = useSyncExternalStore(
    attachments.subscribe,
    attachments.get,
    attachments.get,
  );
  return { attachments, state };
}
