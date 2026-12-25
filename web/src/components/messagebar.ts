// The message bar at the bottom of the app pages (the "messagebar" partial
// in public/partials.html).
//
// It shows the latest message, colour-coded by kind:
//   ok     green   something worked ("Now working in WH2 · PICK.")
//   error  red     something failed; stays highlighted until the next message
//   info   neutral a hint, possibly with an action ("Choose a device …  Cancel")
// ok and info lose their highlight after a few seconds; the text stays.
// Errors are announced to screen readers at once, the rest politely.
//
// The history button lists the messages of this page, newest first (at most
// historyLimit). They are not kept across reloads.
//
// status is quieter: a neutral line such as "6 rows loaded" that is not
// kept in the history and not announced, and that never replaces an error,
// a message with an action, or a message younger than a few seconds.
//
// progress shows how far a longer job is ("Recalculate: 3 of 20"), with a
// bar and possibly an action (Stop). It replaces whatever is shown, is not
// kept in the history, and status does not replace it; the next message
// (the job's result) ends it.
//
// Usage: messageBar.ok("Saved."), messageBar.error("…"),
//        messageBar.ok("Link copied:", "https://…") (with a link after the text),
//        messageBar.info("…", { label: "Cancel", run: () => … }),
//        messageBar.status("6 rows loaded."),
//        messageBar.progress("Recalculate: 3 of 20", 0.15, { label: "Stop", run: () => … }).
// initMessageBar() wires up the history; call it once per page.

import { byId } from "../core/dom.ts";
import { formatClock } from "../grid/prefs.ts";

export type MessageKind = "ok" | "error" | "info";

export interface MessageAction {
  label: string;
  run: () => void;
}

interface Entry {
  kind: MessageKind;
  text: string;
  /** A link shown after the text, e.g. the one just copied. */
  link?: string;
  at: Date;
}

/** All user-visible strings of the message bar, ready for the i18n catalog. */
const strings = {
  ready: "Ready",
  empty: "No messages yet.",
  kind: { ok: "OK:", error: "Error:", info: "Note:" },
} as const;

const icons: Record<MessageKind | "none", string> = {
  ok: "check_circle",
  error: "error",
  info: "info",
  none: "radio_button_unchecked",
};

const historyLimit = 50;
const fadeAfterMs = 6000;
/** Message times: the clock in the preferred time zone, always with seconds. */
const timeFormat = { format: (t: Date) => formatClock(t, true) };

let els: ReturnType<typeof elements> | undefined;
const history: Entry[] = [];
let action: MessageAction | undefined;
let fadeTimer = 0;
/** When the last message (not status) was shown (performance.now()). */
let shownAt = -Infinity;
/** A job's progress is shown (showProgress), until the next message. */
let progressing = false;

function elements() {
  return {
    bar: byId("msgbar", HTMLElement),
    icon: byId("msgbar-icon", HTMLElement),
    text: byId("msgbar-text", HTMLElement),
    time: byId("msgbar-time", HTMLTimeElement),
    action: byId("msgbar-action", HTMLButtonElement),
    historyButton: byId("msgbar-history", HTMLButtonElement),
    count: byId("msgbar-count", HTMLElement),
    log: byId("msgbar-log", HTMLElement),
    list: byId("msgbar-list", HTMLOListElement),
    clear: byId("msgbar-clear", HTMLButtonElement),
    progress: byId("msgbar-progress", HTMLProgressElement),
    status: byId("msgbar-status", HTMLElement),
    alert: byId("msgbar-alert", HTMLElement),
  };
}

function get(): NonNullable<typeof els> {
  els ??= elements();
  return els;
}

/** Wires up the message bar of the current page. Call once. */
export function initMessageBar(): void {
  const e = get();
  e.action.addEventListener("click", () => {
    const run = action?.run;
    setAction(undefined);
    run?.();
  });

  const isOpen = (): boolean => !e.log.hidden;
  const close = (returnFocus: boolean): void => {
    if (!isOpen()) return;
    e.log.hidden = true;
    e.historyButton.setAttribute("aria-expanded", "false");
    if (returnFocus) e.historyButton.focus();
  };
  e.historyButton.addEventListener("click", () => {
    if (isOpen()) return close(false);
    renderHistory();
    e.log.hidden = false;
    e.historyButton.setAttribute("aria-expanded", "true");
  });
  e.log.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape") {
      ev.preventDefault();
      close(true);
    }
  });
  e.historyButton.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && isOpen()) {
      ev.preventDefault();
      close(false);
    }
  });
  document.addEventListener("pointerdown", (ev) => {
    if (!e.log.contains(ev.target as Node) && !e.historyButton.contains(ev.target as Node)) close(false);
  });
  e.clear.addEventListener("click", () => {
    history.length = 0;
    clearTimeout(fadeTimer);
    setAction(undefined);
    e.bar.dataset.kind = "none";
    e.bar.removeAttribute("data-fresh");
    e.icon.textContent = icons.none;
    e.text.textContent = strings.ready;
    e.time.textContent = "";
    e.time.removeAttribute("datetime");
    endProgress();
    updateCount();
    close(true);
  });
}

/** The link of a message, opening in a new browser tab. */
function linkElement(href: string): HTMLAnchorElement {
  const a = document.createElement("a");
  a.className = "msgbar-link";
  a.href = href;
  a.target = "_blank";
  a.rel = "noopener";
  a.textContent = href;
  return a;
}

function show(kind: MessageKind, text: string, act?: MessageAction, link?: string): void {
  const e = get();
  endProgress();
  const entry: Entry = { kind, text, at: new Date(), ...(link ? { link } : {}) };
  history.unshift(entry);
  history.length = Math.min(history.length, historyLimit);

  e.bar.dataset.kind = kind;
  e.bar.dataset.fresh = "";
  e.icon.textContent = icons[kind];
  e.text.replaceChildren(text);
  if (link) e.text.append(" ", linkElement(link));
  e.text.title = link ? `${text} ${link}` : text; // the full text, where the bar cuts it off
  e.time.dateTime = entry.at.toISOString();
  e.time.textContent = timeFormat.format(entry.at);
  setAction(act);
  updateCount();
  if (!e.log.hidden) renderHistory();

  // Announce: re-setting the text makes screen readers read it again.
  const region = kind === "error" ? e.alert : e.status;
  region.textContent = "";
  requestAnimationFrame(() => (region.textContent = e.text.title));

  shownAt = performance.now();
  clearTimeout(fadeTimer);
  if (kind !== "error") fadeTimer = window.setTimeout(() => e.bar.removeAttribute("data-fresh"), fadeAfterMs);
}

function showStatus(text: string, iconName: string): void {
  const e = get();
  if (progressing || e.bar.dataset.kind === "error" || action || performance.now() - shownAt < fadeAfterMs) return;
  const at = new Date();
  e.bar.dataset.kind = "none";
  e.bar.removeAttribute("data-fresh");
  e.icon.textContent = iconName;
  e.text.textContent = text;
  e.text.title = text;
  e.time.dateTime = at.toISOString();
  e.time.textContent = timeFormat.format(at);
}

function showProgress(text: string, part: number, act?: MessageAction): void {
  const e = get();
  const at = new Date();
  clearTimeout(fadeTimer);
  e.bar.dataset.kind = "none";
  e.bar.removeAttribute("data-fresh");
  e.icon.textContent = "progress_activity";
  e.text.textContent = text;
  e.text.title = text;
  e.time.dateTime = at.toISOString();
  e.time.textContent = timeFormat.format(at);
  e.progress.value = Math.min(1, Math.max(0, part));
  e.progress.hidden = false;
  setAction(act);
  if (!progressing) {
    // Announced once, when it starts; the result is announced as a message.
    e.status.textContent = "";
    requestAnimationFrame(() => (e.status.textContent = text));
  }
  progressing = true;
}

function endProgress(): void {
  if (!progressing) return;
  progressing = false;
  get().progress.hidden = true;
}

function setAction(act: MessageAction | undefined): void {
  const e = get();
  action = act;
  e.action.hidden = !act;
  e.action.textContent = act?.label ?? "";
}

function updateCount(): void {
  const e = get();
  e.count.textContent = String(history.length);
  e.historyButton.disabled = history.length === 0;
}

function renderHistory(): void {
  const e = get();
  e.list.replaceChildren();
  if (history.length === 0) {
    const li = document.createElement("li");
    li.className = "msgbar-list-empty";
    li.textContent = strings.empty;
    e.list.append(li);
    return;
  }
  for (const m of history) {
    const li = document.createElement("li");
    li.dataset.kind = m.kind;
    const icon = document.createElement("span");
    icon.className = "icon icon-sm";
    icon.setAttribute("aria-hidden", "true");
    icon.translate = false;
    icon.textContent = icons[m.kind];
    const text = document.createElement("span");
    text.className = "msgbar-list-text";
    const kind = document.createElement("span");
    kind.className = "visually-hidden";
    kind.textContent = `${strings.kind[m.kind]} `; // the colour and icon, for screen readers
    text.append(kind, m.text);
    if (m.link) text.append(" ", linkElement(m.link));
    const time = document.createElement("time");
    time.dateTime = m.at.toISOString();
    time.textContent = timeFormat.format(m.at);
    li.append(icon, text, time);
    e.list.append(li);
  }
}

/** Posts messages to the message bar. */
export const messageBar = {
  /** link: shown after the text, e.g. a link just copied. */
  ok: (text: string, link?: string): void => show("ok", text, undefined, link),
  /** act: what may help, e.g. reload. */
  error: (text: string, act?: MessageAction): void => show("error", text, act),
  info: (text: string, act?: MessageAction, link?: string): void => show("info", text, act, link),
  /** A neutral status line, not kept in the history (see above); icon is a Material icon name. */
  status: (text: string, icon = "check"): void => showStatus(text, icon),
  /** How far a job is (part: 0 to 1), with act, e.g. Stop; the next message ends it (see above). */
  progress: (text: string, part: number, act?: MessageAction): void => showProgress(text, part, act),
  /** Removes the action of the latest message, once it no longer applies. */
  clearAction: (): void => setAction(undefined),
};
