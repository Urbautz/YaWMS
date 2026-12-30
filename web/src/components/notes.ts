// Comments and documents (attached files) of a record: two tabs of the
// detail panel under the fields (grid/record.ts RelatedTab), before the
// related lists, for the records of every list. Server:
// /api/notes/{list}/{id}/… (server/internal/child/notes.go).
//
// Adding needs the comment right (meta.canComment), deleting write
// (meta.canWrite), also for one's own. Nothing can be edited. What was added
// and deleted shows in the record's history (noteEvents), where a deleted
// document can still be opened.
//
// Files chosen or dropped are uploaded at once, one after the other; one that
// failed stays listed with the reason. The browser checks type and size, and scales images over
// 5 MB down (core/imagescale.ts); the server checks everything again.
//
// A text not sent and files not uploaded are kept per record while the
// page is open, so going to another record and back loses nothing. A change
// is announced to all views of the record (yawms:notechange).

import { api, errorCode, upload } from "../core/api.ts";
import { maxFileSize, maxImageSize, scaleImage } from "../core/imagescale.ts";
import { formatTime } from "../grid/format.ts";
import { icon, iconButton } from "../grid/popup.ts";
import { formatDecimal } from "../grid/prefs.ts";
import { recordName, type RecordConfig, type RelatedTab, type YawmsRecord } from "../grid/record.ts";
import { DataError, type ListMeta, type Row } from "../grid/types.ts";
import { call, reportListError, sessionCodes } from "./listview.ts";
import { messageBar } from "./messagebar.ts";

/** All user-visible strings, ready for the i18n catalog. */
const strings = {
  comments: "Comments",
  documents: "Documents",
  loading: "Loading …",
  failed: "This could not be loaded.",
  retry: "Try again",
  more: "Older ones are not shown.",
  noComments: "No comments yet.",
  noDocuments: "No documents yet.",
  comment: "New comment",
  commentHint: "Write a comment …",
  add: "Add",
  addHint: "Add the comment (Ctrl+Enter)",
  commentAdded: (record: string) => `Comment added to ${record}.`,
  deleteComment: "Delete this comment",
  deleteCommentConfirm: (author: string) => `Delete the comment of ${author}? It can still be seen in the history.`,
  commentDeleted: "Comment deleted.",
  choose: "Choose files",
  drop: "or drop them here",
  pending: "Files being uploaded",
  waiting: "Waiting …",
  leaveOut: (name: string) => `Leave out ${name}`,
  scaling: "Scaling down …",
  scaled: (before: string, after: string) => `scaled down: ${before} → ${after}`,
  scaledFrame: "first frame only",
  uploading: (percent: number) => `${percent} %`,
  uploaded: (name: string, record: string, note: string) => `${name} added to ${record}${note ? ` (${note})` : ""}.`,
  uploadedN: (n: number, record: string) => `${n} documents added to ${record}.`,
  notUploaded: (name: string, why: string) => `${name} not uploaded: ${why}`,
  open: (name: string) => `Open ${name} in a new browser tab`,
  download: (name: string) => `Download ${name}`,
  deleteDocument: (name: string) => `Delete ${name}`,
  deleteDocumentConfirm: (name: string) => `Delete ${name}? It can still be opened from the history.`,
  documentDeleted: (name: string) => `${name} deleted.`,
  size: (mb: string) => `${mb} MB`,
  sizeKB: (kb: string) => `${kb} KB`,
  added: { comment: "Comment added", document: "Document added" },
  deleted: { comment: "Comment deleted", document: "Document deleted" },
  /** Why something was refused, by the API's error code. */
  why: {
    tooLarge: "It is larger than 25 MB.",
    imageTooLarge: "The image is larger than 5 MB.",
    unsupportedType: "Files of this type are not allowed.",
    wrongContent: "The content does not match the file type, or it is protected by a password.",
    macros: "It contains macros. Save it without them.",
    empty: "The file is empty.",
    invalidName: "The file name cannot be used.",
    invalidText: "The comment is empty or too long.",
    notScaled: "The image could not be scaled down to 5 MB.",
    unreadable: "The file could not be read.",
    notFound: "It no longer exists.",
    forbidden: "Your role may not do this.",
    network: "Cannot reach the server. Check your connection and try again.",
    other: "The server refused. Try again later.",
  } as Record<string, string>,
} as const;

const why = (code: string): string => strings.why[code] ?? strings.why.other!;

interface Note {
  id: string;
  author: string;
  at: string;
}

interface CommentNote extends Note {
  text: string;
}

interface DocumentNote extends Note {
  name: string;
  type: string;
  size: number;
}

/** The icon of each file type (package document), and whether the browser opens it. */
const fileTypes: Record<string, { icon: string; mime?: string; inline?: boolean }> = {
  doc: { icon: "description" },
  docx: { icon: "description" },
  odt: { icon: "description" },
  xls: { icon: "table_chart" },
  xlsx: { icon: "table_chart" },
  ods: { icon: "table_chart" },
  ppt: { icon: "slideshow" },
  pptx: { icon: "slideshow" },
  odp: { icon: "slideshow" },
  pdf: { icon: "picture_as_pdf", inline: true },
  zpl: { icon: "label" },
  jpg: { icon: "image", mime: "image/jpeg", inline: true },
  jpeg: { icon: "image", mime: "image/jpeg", inline: true },
  png: { icon: "image", mime: "image/png", inline: true },
  gif: { icon: "image", mime: "image/gif", inline: true },
  webp: { icon: "image", mime: "image/webp", inline: true },
  bmp: { icon: "image", mime: "image/bmp", inline: true },
};

const accept = Object.keys(fileTypes)
  .map((x) => `.${x}`)
  .join(",");

const maxCommentLength = 4000; // store.MaxComment

/** "1.2 MB", "340 KB". */
function formatSize(bytes: number): string {
  const kb = bytes / 1024;
  return kb < 1000 ? strings.sizeKB(formatDecimal(Math.max(1, Math.round(kb)), 0, 0)) : strings.size(formatDecimal(kb / 1024, 1, 1));
}

const baseURL = (list: string, id: string): string => `/api/notes/${encodeURIComponent(list)}/${encodeURIComponent(id)}`;

// --- changes ---

const changeEvent = "yawms:notechange";

function announce(list: string, id: string): void {
  document.dispatchEvent(new CustomEvent(changeEvent, { detail: { list, id } }));
}

/** Calls run when comments or documents of a record of list changed, as long as el is in the page. */
function onChange(el: Element, list: string, run: (id: string) => void): void {
  let shown = false;
  const listener = (ev: Event) => {
    shown ||= el.isConnected;
    if (shown && !el.isConnected) {
      document.removeEventListener(changeEvent, listener);
      return;
    }
    const d = (ev as CustomEvent<{ list: string; id: string }>).detail;
    if (d.list === list) run(d.id);
  };
  document.addEventListener(changeEvent, listener);
}

/** Keeps the counts and the history of the detail panel in step with the comments and documents of its record. */
export function followNotes(record: YawmsRecord, list: string): void {
  onChange(record, list, (id) => {
    if (record.recordId === id) record.refreshRelated();
  });
}

// --- history ---

interface NoteChange {
  kind: "comment" | "document";
  id: string;
  op: string;
  at: string;
  by: string;
  text?: string;
  name?: string;
  requestId?: string;
}

/** The comments and documents added to and deleted from a record of list, for its history. */
export function noteEvents(list: string): NonNullable<RecordConfig["events"]> {
  return async (id) => {
    const base = baseURL(list, id);
    const res = await call<{ changes: NoteChange[]; more: boolean }>("GET", `${base}/history`);
    return {
      more: res?.more ?? false,
      events: (res?.changes ?? []).map((c) => {
        const op = c.op === "delete" ? "delete" : "create";
        return {
          op,
          at: c.at,
          by: c.by,
          title: (op === "delete" ? strings.deleted : strings.added)[c.kind],
          text: (c.kind === "comment" ? c.text : c.name) ?? "",
          ...(c.requestId ? { requestId: c.requestId } : {}),
          ...(c.kind === "document" ? { href: `${base}/documents/${encodeURIComponent(c.id)}` } : {}),
        };
      }),
    };
  };
}

// --- the tabs ---

/** A file chosen for upload. */
interface PendingFile {
  name: string;
  /** What is sent: the file, or the image scaled down. */
  blob: Blob;
  /** ready: waits for its turn; failed: can be tried again; refused: cannot be uploaded. */
  state: "scaling" | "ready" | "uploading" | "failed" | "refused";
  /** How it was scaled, or why it failed or is refused. */
  note: string;
  /** Sent so far, 0 to 1. */
  progress: number;
}

/** What is not sent yet, by record ("list/id"). */
interface Draft {
  text: string;
  files: PendingFile[];
  uploading: boolean;
}

const drafts = new Map<string, Draft>();

/** Images are scaled one after the other: a photo takes 50 MB of memory and more while it is open. */
let scaling: Promise<unknown> = Promise.resolve();

function draftOf(list: string, id: string): Draft {
  const key = `${list}/${id}`;
  let d = drafts.get(key);
  if (!d) {
    d = { text: "", files: [], uploading: false };
    drafts.set(key, d);
  }
  return d;
}

/** The tabs Comments and Documents for records of meta. */
export function noteTabs(meta: ListMeta): RelatedTab[] {
  if (meta.noNotes) return [];
  // Both tabs ask for their count at once: one request for both.
  let counting: { id: string; result: Promise<{ comments: number; documents: number } | undefined> } | undefined;
  const count = (what: "comments" | "documents") => async (row: Row) => {
    if (counting?.id !== row.id) {
      const mine = { id: row.id, result: call<{ comments: number; documents: number }>("GET", `${baseURL(meta.id, row.id)}/count`) };
      counting = mine;
      const done = () => {
        if (counting === mine) counting = undefined;
      };
      mine.result.then(done, done);
    }
    return (await counting.result)?.[what];
  };
  return [
    { title: strings.comments, icon: "chat_bubble", count: count("comments"), ...notesPanel(meta, commentsPanel) },
    { title: strings.documents, icon: "attach_file", count: count("documents"), ...notesPanel(meta, documentsPanel) },
  ];
}

/** The record a panel shows. */
interface Shown {
  id: string;
  /** Its code, for messages. */
  name: string;
  base: string;
  draft: Draft;
}

interface Panel {
  root: HTMLElement;
  /** Shows the record: its draft at once, its entries when loaded. */
  show(shown: Shown): void;
  load(): void;
}

/** show and refresh of a tab whose panel make builds when it is first opened. */
function notesPanel(meta: ListMeta, make: (meta: ListMeta) => Panel): Pick<RelatedTab, "show" | "refresh"> {
  let panel: Panel | undefined;
  let current = "";
  return {
    show(container, row) {
      if (!panel) {
        panel = make(meta);
        const p = panel;
        container.replaceChildren(p.root);
        onChange(p.root, meta.id, (id) => {
          if (id === current) p.load();
        });
      }
      current = row.id;
      const code = row[meta.key];
      panel.show({
        id: row.id,
        name: (typeof code === "string" && code) || recordName(row, meta.key, meta.label) || meta.title,
        base: baseURL(meta.id, row.id),
        draft: draftOf(meta.id, row.id),
      });
    },
    refresh: () => panel?.load(),
  };
}

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text = ""): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  e.className = cls;
  if (text) e.textContent = text;
  return e;
}

/** The list of entries of a panel, loaded from path of the shown record. */
function entryList<T extends Note>(what: "comments" | "documents", empty: string, item: (note: T, shown: Shown) => HTMLElement) {
  const root = el("div", "no-entries");
  root.setAttribute("aria-live", "polite");
  let shown: Shown | undefined;
  let loads = 0;
  const load = (): void => {
    const s = shown;
    if (!s) return;
    const n = ++loads;
    call<Record<string, unknown>>("GET", `${s.base}/${what}`).then(
      (res) => {
        if (n !== loads) return;
        const notes = (res?.[what] ?? []) as T[];
        if (notes.length === 0) {
          root.replaceChildren(el("p", "no-note", empty));
          return;
        }
        const ul = el("ul", "no-list");
        ul.append(...notes.map((x) => item(x, s)));
        root.replaceChildren(ul, ...(res?.more ? [el("p", "no-note", strings.more)] : []));
      },
      (err: unknown) => {
        if (n !== loads) return;
        reportListError(err);
        const again = el("button", "link-button", strings.retry);
        again.type = "button";
        again.addEventListener("click", load);
        const p = el("p", "no-note no-error", `${strings.failed} `);
        p.append(again);
        root.replaceChildren(p);
      },
    );
  };
  return {
    root,
    load,
    show(s: Shown): void {
      shown = s;
      root.replaceChildren(el("p", "no-note", strings.loading));
      load();
    },
  };
}

/** "anna · 22.12.2026 10:14", with the size of a document in front. */
function byline(note: Note, size = ""): HTMLElement {
  const p = el("p", "no-by");
  const time = el("time", "", formatTime(note.at));
  time.dateTime = note.at;
  if (size) p.append(el("span", "", size));
  p.append(el("span", "no-author", note.author), time);
  return p;
}

/** Deletes a comment or document after a confirmation. */
async function remove(list: string, shown: Shown, what: "comments" | "documents", id: string, button: HTMLButtonElement, confirm: string, done: string): Promise<void> {
  if (!window.confirm(confirm)) return;
  button.disabled = true;
  try {
    await call("POST", `${shown.base}/${what}/${encodeURIComponent(id)}/delete`);
    messageBar.ok(done);
  } catch (err) {
    button.disabled = false;
    if (!(err instanceof DataError) || sessionCodes.has(err.code)) {
      reportListError(err);
      return;
    }
    messageBar.error(why(err.code));
    if (err.code !== "notFound") return;
  }
  announce(list, shown.id);
}

// --- comments ---

function commentsPanel(meta: ListMeta): Panel {
  const root = el("div", "no");
  let shown: Shown | undefined;
  const list = entryList<CommentNote>("comments", strings.noComments, (c, s) => {
    const li = el("li", "no-entry");
    const body = el("div", "no-body");
    body.append(byline(c), el("p", "no-text", c.text));
    li.append(body);
    if (meta.canWrite) {
      const del = iconButton("delete", strings.deleteComment, "g-icon-button no-delete");
      del.addEventListener("click", () => void remove(meta.id, s, "comments", c.id, del, strings.deleteCommentConfirm(c.author), strings.commentDeleted));
      li.append(del);
    }
    return li;
  });

  let restore = (): void => undefined;
  if (meta.canComment) {
    const form = el("form", "no-form");
    const input = el("textarea", "no-input");
    input.rows = 2;
    input.maxLength = maxCommentLength;
    input.placeholder = strings.commentHint;
    input.setAttribute("aria-label", strings.comment);
    const foot = el("div", "no-foot");
    const add = el("button", "primary");
    add.type = "submit";
    add.title = strings.addHint;
    add.append(icon("send", "icon-sm"), document.createTextNode(strings.add));
    foot.append(add);
    form.append(input, foot);
    root.append(form);

    let busy = false;
    const update = () => {
      add.disabled = busy || input.value.trim() === "";
    };
    input.addEventListener("input", () => {
      if (shown) shown.draft.text = input.value;
      update();
    });
    input.addEventListener("keydown", (ev) => {
      if (ev.key !== "Enter" || !(ev.ctrlKey || ev.metaKey)) return;
      ev.preventDefault();
      form.requestSubmit();
    });
    restore = () => {
      input.value = shown?.draft.text ?? "";
      update();
    };
    const send = async (s: Shown): Promise<void> => {
      const text = input.value;
      if (busy || text.trim() === "") return;
      busy = true;
      update();
      let code = "";
      try {
        const res = await api("POST", `${s.base}/comments`, { text });
        if (!res.ok) code = errorCode(res) || "other";
      } catch {
        code = "network";
      }
      busy = false;
      if (code) {
        if (sessionCodes.has(code)) reportListError(new DataError(code));
        else messageBar.error(why(code));
        update();
        return;
      }
      // What was typed meanwhile stays.
      if (s.draft.text === text) s.draft.text = "";
      if (shown === s) restore();
      else update();
      messageBar.ok(strings.commentAdded(s.name));
      announce(meta.id, s.id);
    };
    form.addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (shown) void send(shown);
    });
  }
  root.append(list.root);
  return {
    root,
    load: list.load,
    show(s) {
      shown = s;
      restore();
      list.show(s);
    },
  };
}

// --- documents ---

function extension(name: string): string {
  const dot = name.lastIndexOf(".");
  return dot < 0 ? "" : name.slice(dot + 1).toLowerCase();
}

function documentsPanel(meta: ListMeta): Panel {
  const root = el("div", "no");
  let shown: Shown | undefined;
  const list = entryList<DocumentNote>("documents", strings.noDocuments, (d, s) => {
    const type = fileTypes[d.type];
    const li = el("li", "no-entry");
    const body = el("div", "no-body");
    const link = el("a", "no-file", d.name);
    link.href = `${s.base}/documents/${encodeURIComponent(d.id)}`;
    link.title = type?.inline ? strings.open(d.name) : strings.download(d.name);
    if (type?.inline) {
      link.target = "_blank";
      link.rel = "noopener";
    }
    body.append(link, byline(d, formatSize(d.size)));
    li.append(icon(type?.icon ?? "attach_file", "no-icon"), body);
    if (meta.canWrite) {
      const del = iconButton("delete", strings.deleteDocument(d.name), "g-icon-button no-delete");
      del.addEventListener("click", () => void remove(meta.id, s, "documents", d.id, del, strings.deleteDocumentConfirm(d.name), strings.documentDeleted(d.name)));
      li.append(del);
    }
    return li;
  });

  let restore = (): void => undefined;
  if (meta.canComment) restore = uploader();
  root.append(list.root);

  /** The drop area and the files to upload; returns what draws them for the shown record. */
  function uploader(): () => void {
    const zone = el("div", "no-drop");
    const input = el("input", "");
    input.type = "file";
    input.multiple = true;
    input.accept = accept;
    input.hidden = true;
    const choose = iconButton("upload_file", strings.choose, "g-button", strings.choose);
    choose.addEventListener("click", () => input.click());
    zone.append(input, choose, el("span", "no-drophint", strings.drop));
    const queue = el("div", "no-queue");
    root.append(zone, queue);

    /** Draws the files again if the panel still shows their record. */
    const redraw = (s: Shown) => {
      if (shown?.id === s.id) draw();
    };

    const take = (s: Shown, files: Iterable<File>): void => {
      for (const file of files) void prepare(s, file).then(() => send(s));
      redraw(s);
    };
    async function prepare(s: Shown, file: File): Promise<void> {
      const ext = extension(file.name);
      const type = fileTypes[ext];
      const p: PendingFile = { name: file.name, blob: file, state: "ready", note: "", progress: 0 };
      const refuse = (code: string) => {
        p.state = "refused";
        p.note = why(code);
      };
      s.draft.files.push(p);
      if (!type) refuse("unsupportedType");
      else if (file.size === 0) refuse("empty");
      else if (file.size > maxFileSize) refuse("tooLarge");
      else if (type.mime && file.size > maxImageSize) {
        p.state = "scaling";
        try {
          const { mime } = type;
          const mine = scaling.then(() => scaleImage(file, file.name, mime));
          scaling = mine.catch(() => undefined);
          const scaled = await mine;
          p.blob = scaled.blob;
          p.name = scaled.name;
          p.note = strings.scaled(formatSize(file.size), formatSize(scaled.blob.size)) + (ext === "gif" ? `, ${strings.scaledFrame}` : "");
          p.state = "ready";
        } catch {
          refuse("notScaled");
        }
        redraw(s);
      }
    }

    async function send(s: Shown): Promise<void> {
      const d = s.draft;
      if (d.uploading) return;
      d.uploading = true;
      const done: PendingFile[] = [];
      for (;;) {
        const p = d.files.find((x) => x.state === "ready");
        if (!p) break; // send is called again when an image being scaled is ready
        p.state = "uploading";
        p.progress = 0;
        redraw(s);
        let code = "";
        try {
          const res = await upload(`${s.base}/documents?name=${encodeURIComponent(p.name)}`, p.blob, (part) => {
            p.progress = part;
            if (shown?.id === s.id) showProgress(p);
          });
          if (!res.ok) code = errorCode(res) || "other";
        } catch {
          code = "network";
        }
        if (!code) {
          d.files.splice(d.files.indexOf(p), 1);
          done.push(p);
          announce(meta.id, s.id);
          continue;
        }
        if (sessionCodes.has(code) || code === "network" || code === "other" || code === "unavailable") {
          // Not the file's fault: it can be tried again, and so can the ones after it.
          for (const x of d.files) {
            if (x !== p && x.state !== "ready") continue;
            x.state = "failed";
            x.note = why(code);
          }
          if (sessionCodes.has(code)) reportListError(new DataError(code));
          else messageBar.error(strings.notUploaded(p.name, why(code)));
          break;
        }
        p.state = "refused";
        p.note = why(code);
        messageBar.error(strings.notUploaded(p.name, p.note));
      }
      d.uploading = false;
      if (done.length === 1) messageBar.ok(strings.uploaded(done[0]!.name, s.name, done[0]!.note));
      else if (done.length > 1) messageBar.ok(strings.uploadedN(done.length, s.name));
      redraw(s);
    }

    const bars = new Map<PendingFile, { bar: HTMLProgressElement; text: HTMLElement }>();
    const showProgress = (p: PendingFile) => {
      const b = bars.get(p);
      if (!b) return;
      b.bar.value = p.progress;
      b.text.textContent = strings.uploading(Math.round(p.progress * 100));
    };

    function draw(): void {
      const s = shown;
      bars.clear();
      queue.replaceChildren();
      if (!s || s.draft.files.length === 0) return;
      const { files } = s.draft;
      const ul = el("ul", "no-list no-pending");
      ul.setAttribute("aria-label", strings.pending);
      for (const p of files) {
        const li = el("li", `no-entry no-${p.state}`);
        const body = el("div", "no-body");
        body.append(el("span", "no-file", p.name));
        const bad = p.state === "refused" || p.state === "failed";
        const sub = el("p", bad ? "no-by no-error" : "no-by");
        if (p.state === "uploading") {
          const bar = el("progress", "no-progress");
          bar.max = 1;
          bar.setAttribute("aria-label", p.name);
          const text = el("span", "");
          sub.append(bar, text);
          bars.set(p, { bar, text });
          showProgress(p);
        } else if (p.state === "scaling") {
          sub.textContent = strings.scaling;
        } else {
          sub.textContent = bad ? p.note : strings.waiting;
          if (p.state === "failed") {
            const again = el("button", "link-button", strings.retry);
            again.type = "button";
            again.addEventListener("click", () => {
              // What stopped one stopped them all.
              for (const x of files) if (x.state === "failed") [x.state, x.note] = ["ready", ""];
              void send(s);
            });
            sub.append(again);
          }
        }
        body.append(sub);
        li.append(icon(bad ? "error" : (fileTypes[extension(p.name)]?.icon ?? "attach_file"), bad ? "no-icon icon-outline" : "no-icon"), body);
        if (p.state !== "uploading") {
          const out = iconButton("close", strings.leaveOut(p.name));
          out.addEventListener("click", () => {
            const i = files.indexOf(p);
            if (i >= 0) files.splice(i, 1);
            draw();
            choose.focus();
          });
          li.append(out);
        }
        ul.append(li);
      }
      queue.append(ul);
    }

    input.addEventListener("change", () => {
      if (shown && input.files) take(shown, [...input.files]);
      input.value = ""; // the same file can be chosen again
    });
    // The whole tab takes files, so that one dropped beside the area does
    // not make the browser leave the page.
    const isFiles = (ev: DragEvent) => ev.dataTransfer?.types.includes("Files") ?? false;
    root.addEventListener("dragover", (ev) => {
      if (!isFiles(ev)) return;
      ev.preventDefault();
      if (ev.dataTransfer) ev.dataTransfer.dropEffect = "copy";
      zone.classList.add("no-over");
    });
    root.addEventListener("dragleave", (ev) => {
      if (!root.contains(ev.relatedTarget as Node | null)) zone.classList.remove("no-over");
    });
    root.addEventListener("drop", (ev) => {
      if (!isFiles(ev)) return;
      ev.preventDefault();
      zone.classList.remove("no-over");
      if (shown && ev.dataTransfer) take(shown, [...ev.dataTransfer.files]);
    });
    return draw;
  }

  return {
    root,
    load: list.load,
    show(s) {
      shown = s;
      restore();
      list.show(s);
    },
  };
}
