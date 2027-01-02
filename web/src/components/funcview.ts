// A tab with a function of the main menu (<template id="tab-function"> in
// home.html). A menu point with an object list on the server shows it
// (listview.ts), "Collections" with a panel of its own (collections.ts); the
// others are not built yet, and the tab says so. When the role changes and the new role may not read it, the tab says so too.
//
// A list opened anew (from the menu, or by the command bar with -v and -f)
// starts with the saved view and filter named, else with the user's own
// defaults, else with those for everyone (viewmenu.ts initialState). A
// function of the list that the command bar asked to run (-e) runs once the
// list is shown (FunctionHost.takeRun, listview.ts ListHost.run).

import { findItem, type Menu } from "../core/menu.ts";
import { query } from "../core/dom.ts";
import { chosenCompany, presetCompany } from "../core/session.ts";
import type { ListState } from "../core/viewstate.ts";
import type { ListMeta } from "../grid/types.ts";
import { type ListHost, type ListRun, loadListMeta, type OpenRecord, renderList, reportListError } from "./listview.ts";
import { collectionsItem, loadCollections, renderCollections } from "./collections.ts";
import { loadMenu } from "./menuload.ts";
import type { View } from "./newtab.ts";
import { text } from "./newtab.ts";
import type { OpenRelated } from "./related.ts";
import { initialState } from "./viewmenu.ts";

/** All user-visible strings of the view, ready for the i18n catalog. */
const strings = {
  notBuilt: "This function is not built yet. It will open here, in this tab.",
  noAccess: "No access",
  noAccessText: (role: string) =>
    `Your role ${role} has no access to this function. Choose another role in the menu bar, or ask an administrator for access.`,
  failed: "Not available",
  failedText: "The menu could not be loaded.",
  failedList: "The list could not be loaded.",
  retry: "Try again",
} as const;

/** What the view asks of the tab it lives in. */
export interface FunctionHost {
  /** The tab now shows title with icon. */
  setTitle(title: string, icon: string): void;
  /** Goes back in this tab, at the latest to the menu. */
  back(): void;
  /** What the view remembered in this tab (restored on Back and Reload). */
  state: unknown;
  /** Remembers the view's state in this tab. */
  saveState(state: unknown): void;
  /** Opens a record of the list (or of a related list) in a sub-tab of this tab (recordview.ts). */
  openRecord(record: OpenRecord): void;
  /** Opens a related list of a record in a sub-tab of this tab (related.ts). */
  openRelated(rel: OpenRelated): void;
  /** Opens a part of what the view shows in a sub-tab of this tab, e.g. a property of a collection. */
  openPart(part: OpenPart): void;
  /** The part sub-tabs of this tab: whether one has unsaved changes; closes them all, without asking. */
  parts: Parts;
  /** The function of the list to run on some objects (the command bar's -e), once: later calls give nothing. */
  takeRun?(): ListRun | undefined;
}

/** A part to open in a sub-tab: the sub-tab with its key is shown if it is open already. */
export interface OpenPart {
  key: string;
  title: string;
  icon: string;
  /** What the part's view starts with (collections.ts PartState). */
  state: unknown;
}

export interface Parts {
  dirty(): boolean;
  close(): void;
}

/** Fills panel with the function itemId from template. */
export function renderFunction(panel: HTMLElement, template: HTMLTemplateElement, itemId: string, host: FunctionHost): View {
  panel.append(template.content.cloneNode(true));
  const crumbArea = query(panel, ".fn-area", HTMLLIElement);
  const crumbItem = query(panel, ".fn-current", HTMLLIElement);
  const header = query(panel, ".fn-head", HTMLElement);
  const headIcon = query(panel, ".fn-icon", HTMLElement);
  const title = query(panel, ".fn-title", HTMLHeadingElement);
  const description = query(panel, ".fn-description", HTMLParagraphElement);
  const content = query(panel, ".fn-content", HTMLElement);
  const backButton = query(panel, ".fn-back", HTMLButtonElement);
  backButton.addEventListener("click", () => host.back());
  let loads = 0;
  let list: { focus(): void } | undefined;

  // The header only carries a message (no access, a load failure): for the
  // function itself the breadcrumb already names it.
  const head = (iconName: string, heading: string, desc: string): void => {
    header.hidden = false;
    headIcon.textContent = iconName;
    title.textContent = heading;
    description.textContent = desc;
    description.hidden = desc === "";
  };
  const noHead = (): void => {
    header.hidden = true;
  };
  const focusTarget = (): HTMLElement => {
    if (!header.hidden) return title;
    return crumbItem.hidden ? backButton : crumbItem;
  };

  const show = (menu: Menu): void => {
    list = undefined;
    const found = findItem(menu, itemId);
    panel.classList.toggle("fn-denied", !found);
    if (!found) {
      panel.classList.remove("fn-list");
      panel.querySelector(".fn")?.classList.remove("fn-list");
      crumbArea.hidden = crumbItem.hidden = true;
      head("lock", strings.noAccess, strings.noAccessText(menu.role));
      content.replaceChildren();
      return;
    }
    const { area, item } = found;
    crumbArea.textContent = area.title;
    crumbItem.textContent = item.title;
    crumbArea.hidden = crumbItem.hidden = false;
    noHead();
    host.setTitle(item.title, item.icon);
    const n = loads;
    Promise.all([loadListMeta(item.id), item.id === collectionsItem ? loadCollections() : undefined]).then(
      ([meta, collections]) => {
        if (n !== loads) return;
        const isList = meta !== undefined;
        panel.classList.toggle("fn-list", isList);
        panel.querySelector(".fn")?.classList.toggle("fn-list", isList);
        if (!meta) {
          content.replaceChildren(text("message info", strings.notBuilt, "p"));
          return;
        }
        const render = (state: ListState | undefined): void => {
          const run = host.takeRun?.();
          const listHost: ListHost = {
            state,
            ...(run ? { run } : {}),
            saveState: (st) => {
              host.state = st;
              host.saveState(st);
            },
            openRecord: (r) => host.openRecord(r),
            openRelated: (rel) => host.openRelated(rel),
          };
          list = collections
            ? renderCollections(content, meta, collections, { ...listHost, openPart: (p) => host.openPart(p), parts: host.parts })
            : renderList(content, meta, listHost);
        };
        const st = host.state as ListState | undefined;
        if (st !== undefined && st.request === undefined) {
          // Another company chosen since: the filter follows it.
          const next = withCompany(meta, st);
          if (next !== st) {
            host.state = next;
            host.saveState(next);
          }
          return render(next);
        }
        // Opened anew: the named or default view and filter first, then the company.
        void initialState(meta, st).then((fresh) => {
          if (n !== loads) return;
          fresh = withCompany(meta, fresh);
          host.state = fresh;
          host.saveState(fresh);
          render(fresh);
        });
      },
      (err: unknown) => {
        if (n !== loads) return;
        reportListError(err);
        head("cloud_off", strings.failed, strings.failedList);
        const b = document.createElement("button");
        b.type = "button";
        b.className = "link-button";
        b.textContent = strings.retry;
        b.addEventListener("click", load);
        content.replaceChildren(b);
      },
    );
  };

  function load(): void {
    const n = ++loads;
    loadMenu().then(
      (m) => n === loads && show(m),
      () => {
        if (n !== loads) return;
        head("cloud_off", strings.failed, strings.failedText);
        const b = document.createElement("button");
        b.type = "button";
        b.className = "link-button";
        b.textContent = strings.retry;
        b.addEventListener("click", load);
        content.replaceChildren(b);
      },
    );
  }

  noHead();
  load();
  return { refresh: load, focus: () => (list ? list.focus() : focusTarget().focus()) };
}

/**
 * st with its filter preset with the company chosen in the session, if the
 * list has records of companies (meta.companyField) and the company has
 * changed since st was preset; st itself if nothing changes. The condition
 * of the company preset before goes, if the user has not removed it.
 */
function withCompany(meta: ListMeta, st: ListState): ListState {
  if (!meta.companyField) return st;
  const company = chosenCompany();
  if (st.company === company) return st;
  const out: ListState = { ...st, company };
  const filter = presetCompany(st.filter, meta.companyField, st.company ?? "", company);
  if (filter) out.filter = filter;
  else delete out.filter;
  return out;
}
