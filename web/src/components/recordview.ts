// A sub-tab with one record of a list (<template id="tab-record"> in
// home.html; tabs.ts kind "record"): the detail panel of the list
// (grid/record.ts), full-size, under the list's tab in the tab list.
//
// It opens from the list, by double-click or Enter on a row or the list's
// View and Edit buttons when the user's setting "Always open records in a
// sub-tab" is on, or with the pop-out button of the detail panel. The rows
// selected at that time come along: "2/5", previous / next go
// through them, and "Save for all" changes them all. Edit opens it in edit
// mode.
//
// The breadcrumb leads back to the list. Saves and deletes are announced
// (listview.ts announceChange), so the list and other tabs of the same list
// show them; the record follows changes made elsewhere while it is not
// being edited. Deleting the record or closing it (✕, Escape) closes the
// sub-tab.
//
// A record that no longer exists (opened from the scratchpad or a link, or
// deleted elsewhere while shown) shows its history, read-only, with its last
// state behind the History button, if the role may see the history; else
// it says so, also in the message bar.
//
// Under the fields are the record's comments and documents (notes.ts) and
// its related lists (related.ts), closed
// until the user opens one. A record of a related list can open in a
// sub-tab of the list it was opened from (e.g. a device under the device
// types' tab); the breadcrumb then leads back to that list.

import { recordLink } from "../core/deeplink.ts";
import { findItem } from "../core/menu.ts";
import { query } from "../core/dom.ts";
import "../grid/record.ts";
import { recordName, type SelectionRef, type YawmsRecord } from "../grid/record.ts";
import { type CompletedStep, DataError, type Row } from "../grid/types.ts";
import { announceChange, forwardMessages, loadListMeta, onRecordChange, remoteSource, reportListError, sessionCodes } from "./listview.ts";
import { loadMenu } from "./menuload.ts";
import { type MessageAction, messageBar } from "./messagebar.ts";
import { logOpener, logTabs } from "./logs.ts";
import type { View } from "./newtab.ts";
import { actionDialogs } from "./actiondialogs.ts";
import { conditionFields, listFields } from "./conditions.ts";
import { followNotes, noteEvents, noteTabs } from "./notes.ts";
import { diagramTabs } from "./workflowdiagramview.ts";
import { workflowTabs } from "./workflows.ts";
import { type OpenRelated, relatedTabs } from "./related.ts";
import { putOnScratchpad, scratchpadObject } from "./scratchpad.ts";
import type { OpenRecord } from "./listview.ts";
import { withCompleted } from "./taskmessage.ts";

/** All user-visible strings of the view, ready for the i18n catalog. */
const strings = {
  noAccess: "No access",
  noAccessText: (role: string) =>
    `Your role ${role} has no access to this list. Choose another role in the menu bar, or ask an administrator for access.`,
  failed: "Not available",
  failedText: "The record could not be loaded.",
  notFound: "Not found",
  notFoundText: "This record no longer exists. It may have been deleted.",
  deletedTitle: "Deleted",
  deletedNoHistory: "This record no longer exists: it has been deleted. Your role may not see its history.",
  retry: "Try again",
  problem: (name: string, message: string) => `${name}: ${message}`,
  saved: (name: string) => `${name} saved.`,
  deactivated: (name: string) => `${name} deactivated.`,
  savedAll: (n: number) => `Saved in ${n} records.`,
  deleted: (name: string) => `${name} deleted.`,
} as const;

/** What the view asks of the sub-tab it lives in. */
export interface RecordHost {
  /** The tab now shows the record id, named title. */
  setRecord(id: string, title: string): void;
  /** Shows the list the record was opened from. */
  toList(): void;
  /** The name of the list Back leads to, if it is not the record's own list. */
  readonly backTitle: string | undefined;
  /** Opens a record of a related list in a sub-tab. */
  openRecord?(record: OpenRecord): void;
  /** Opens a related list of the record in a sub-tab. */
  openRelated?(rel: OpenRelated): void;
  /** Closes the sub-tab. */
  close(): void;
  /** What the view remembered in this tab (RecordState). */
  state: unknown;
  saveState(state: unknown): void;
}

/** What a record tab remembers: the rows selected when it was opened. */
export interface RecordState {
  selection?: SelectionRef[];
  /** Start in edit mode (the list's Edit button); dropped once done. */
  edit?: boolean;
}

/** The longest selection a sub-tab takes along. */
export const maxSelection = 500;

/** Fills panel with record recordId of list itemId from template. */
export function renderRecordTab(panel: HTMLElement, template: HTMLTemplateElement, itemId: string, recordId: string, host: RecordHost): View {
  panel.append(template.content.cloneNode(true));
  const listName = query(panel, ".fn-list-name", HTMLElement);
  const crumbItem = query(panel, ".fn-current", HTMLLIElement);
  const header = query(panel, ".fn-head", HTMLElement);
  const headIcon = query(panel, ".fn-icon", HTMLElement);
  const title = query(panel, ".fn-title", HTMLHeadingElement);
  const description = query(panel, ".fn-description", HTMLParagraphElement);
  const content = query(panel, ".fn-content", HTMLElement);
  query(panel, ".fn-back", HTMLButtonElement).addEventListener("click", () => host.toList());
  panel.classList.add("fn-list");

  let current = recordId;
  let record: YawmsRecord | undefined;
  let loads = 0;

  const head = (iconName: string, heading: string, desc: string): void => {
    header.hidden = false;
    headIcon.textContent = iconName;
    title.textContent = heading;
    description.textContent = desc;
    description.hidden = desc === "";
  };
  const retry = (): HTMLButtonElement => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "link-button";
    b.textContent = strings.retry;
    b.addEventListener("click", load);
    return b;
  };
  const failed = (err: unknown): void => {
    record = undefined;
    if (err instanceof DataError && err.code === "notFound") {
      head("search_off", strings.notFound, strings.notFoundText);
      content.replaceChildren();
      return;
    }
    reportListError(err);
    head("cloud_off", strings.failed, strings.failedText);
    content.replaceChildren(retry());
  };

  async function show(n: number): Promise<void> {
    const menu = await loadMenu();
    if (n !== loads) return;
    const found = findItem(menu, itemId);
    if (!found) {
      record = undefined;
      head("lock", strings.noAccess, strings.noAccessText(menu.role));
      content.replaceChildren();
      return;
    }
    listName.textContent = host.backTitle ?? found.item.title;
    const meta = await loadListMeta(itemId);
    if (n !== loads) return;
    if (!meta) throw new DataError("unknownList");
    const source = remoteSource(meta.id);
    // A deleted record: its last state, from the history.
    let row: Row;
    let deletedAt: string | undefined;
    try {
      row = await source.row(current);
    } catch (err) {
      if (!(err instanceof DataError && err.code === "notFound")) throw err;
      if (!meta.canHistory) {
        if (n !== loads) return;
        record = undefined;
        head("search_off", strings.deletedTitle, strings.deletedNoHistory);
        content.replaceChildren();
        messageBar.error(strings.deletedNoHistory);
        return;
      }
      const last = (await source.history(current)).entries[0];
      if (last?.op !== "delete") throw err;
      row = last.row;
      deletedAt = last.changedAt;
    }
    if (n !== loads) return;

    const name = (r: Row | undefined) => recordName(r, meta.key, meta.label) || meta.title;
    const rec = document.createElement("yawms-record") as YawmsRecord;
    rec.configure({
      fields: meta.fields,
      source,
      keyField: meta.key,
      labelField: meta.label,
      listTitle: meta.title,
      canWrite: meta.canWrite && !deletedAt,
      canDelete: meta.canDelete && !deletedAt,
      canHistory: meta.canHistory,
      keepsHistory: meta.history,
      navigation: false,
      linkFor: (id) => recordLink(itemId, id),
      scratchpad: (r, withRemark) => void putOnScratchpad(scratchpadObject(meta, r), meta.title, withRemark),
      ...(deletedAt
        ? {}
        : {
            related: [
              ...workflowTabs(meta, host.openRecord ? { openRecord: host.openRecord } : {}),
              ...logTabs(meta, host.openRecord ? { openRecord: host.openRecord } : {}),
              ...diagramTabs(meta, host.openRecord ? { openRecord: host.openRecord } : {}),
              ...noteTabs(meta),
              ...relatedTabs(meta, {
                ...(host.openRecord ? { openRecord: host.openRecord } : {}),
                ...(host.openRelated ? { openList: host.openRelated } : {}),
              }),
            ],
          }),
      events: noteEvents(meta.id),
      ...logOpener(host.openRecord ? { openRecord: host.openRecord } : {}),
      conditions: conditionFields,
      listFields,
      locks: meta.locks ?? [],
      actions: meta.actions ?? [],
      dialogs: actionDialogs,
    });
    followNotes(rec, meta.id);
    const state = (host.state ?? {}) as RecordState;
    rec.setSelection(Array.isArray(state.selection) ? state.selection.slice(0, maxSelection) : []);
    header.hidden = true;
    content.replaceChildren(rec);
    record = rec;

    const showRow = (r: Row) => {
      rec.show(r);
      current = r.id;
      crumbItem.textContent = name(r);
      host.setRecord(r.id, name(r));
    };
    const remember = () => host.saveState({ selection: rec.selected } satisfies RecordState);
    if (deletedAt) {
      rec.showDeleted(row, deletedAt);
      crumbItem.textContent = name(row);
      host.setRecord(row.id, name(row));
    } else {
      showRow(row);
      if (state.edit) {
        void rec.edit();
        remember(); // once: a reload shows the record again, not in edit mode
      }
    }

    rec.addEventListener("close", () => host.close());
    rec.addEventListener("problem", (ev) => {
      const { message, action } = (ev as CustomEvent<{ message: string; action?: MessageAction }>).detail;
      messageBar.error(strings.problem(rec.heading, message), action);
    });
    rec.addEventListener("navigate", (ev) => {
      const { ref } = (ev as CustomEvent<{ ref?: SelectionRef }>).detail;
      if (!ref) return;
      source.row(ref.id).then(
        (r) => {
          if (record !== rec) return;
          showRow(r);
          remember();
          rec.focusTitle();
        },
        (err: unknown) => reportListError(err),
      );
    });
    forwardMessages(rec);
    rec.addEventListener("saved", (ev) => {
      const { row: r, deactivated, message, completed } = (ev as CustomEvent<{ row: Row; deactivated?: boolean; message?: string; completed?: CompletedStep[] }>).detail;
      messageBar.ok(withCompleted(message ?? (deactivated ? strings.deactivated(name(r)) : strings.saved(name(r))), completed));
      showRow(r);
      remember();
      announceChange(meta.id, panel, { rows: [r] });
    });
    rec.addEventListener("savedall", (ev) => {
      const { rows, failed: bad } = (ev as CustomEvent<{ rows: Row[]; failed: { error: unknown }[] }>).detail;
      const lost = bad.find(({ error }) => error instanceof DataError && sessionCodes.has(error.code));
      if (lost) reportListError(lost.error);
      else if (bad.length === 0) messageBar.ok(strings.savedAll(rows.length));
      if (rows[0]) showRow(rows[0]);
      remember();
      announceChange(meta.id, panel, { rows });
    });
    rec.addEventListener("reloaded", (ev) => showRow((ev as CustomEvent<{ row: Row }>).detail.row));
    rec.addEventListener("deleted", (ev) => {
      const { row: r } = (ev as CustomEvent<{ row: Row }>).detail;
      messageBar.ok(strings.deleted(name(r)));
      announceChange(meta.id, panel, { deleted: [r.id] });
      host.close();
    });

    // Changed elsewhere (the list, another tab): follow while not editing.
    onRecordChange(panel, meta.id, (change) => {
      if (record !== rec) return;
      if (change.deleted?.includes(current)) {
        if (!rec.dirty) load(); // now shows its history
        return;
      }
      const r = change.rows?.find((x) => x.id === current);
      if (r && !rec.dirty && r.version !== rec.shown?.version) showRow(r);
    });
  }

  function load(): void {
    // A record being edited stays as it is (e.g. when another role is chosen).
    if (record?.dirty) return;
    const n = ++loads;
    show(n).catch((err: unknown) => {
      if (n === loads) failed(err);
    });
  }

  load();
  return {
    refresh: load,
    focus: () => {
      if (record) record.focusTitle();
      else if (!header.hidden) title.focus();
      else crumbItem.focus();
    },
  };
}
