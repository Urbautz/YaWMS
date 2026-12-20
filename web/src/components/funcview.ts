// A tab with a function of the main menu (<template id="tab-function"> in
// home.html). No function is built yet: the tab shows which one it is. When
// the role changes and the new role may not read it, the tab says so.

import { findItem, type Menu } from "../core/menu.ts";
import { query } from "../core/dom.ts";
import { loadMenu } from "./menuload.ts";
import type { View } from "./newtab.ts";
import { text } from "./newtab.ts";

/** All user-visible strings of the view, ready for the i18n catalog. */
const strings = {
  loading: "Loading",
  notBuilt: "This function is not built yet. It will open here, in this tab.",
  noAccess: "No access",
  noAccessText: (role: string) =>
    `Your role ${role} has no access to this function. Choose another role in the menu bar, or ask an administrator for access.`,
  failed: "Not available",
  failedText: "The menu could not be loaded.",
  retry: "Try again",
} as const;

/** What the view asks of the tab it lives in. */
export interface FunctionHost {
  /** The tab now shows title with icon. */
  setTitle(title: string, icon: string): void;
  /** Goes back in this tab, at the latest to the menu. */
  back(): void;
}

/** Fills panel with the function itemId from template. */
export function renderFunction(panel: HTMLElement, template: HTMLTemplateElement, itemId: string, host: FunctionHost): View {
  panel.append(template.content.cloneNode(true));
  const crumbArea = query(panel, ".fn-area", HTMLLIElement);
  const crumbItem = query(panel, ".fn-current", HTMLLIElement);
  const headIcon = query(panel, ".fn-icon", HTMLElement);
  const title = query(panel, ".fn-title", HTMLHeadingElement);
  const description = query(panel, ".fn-description", HTMLParagraphElement);
  const content = query(panel, ".fn-content", HTMLElement);
  query(panel, ".fn-back", HTMLButtonElement).addEventListener("click", () => host.back());
  let loads = 0;

  const head = (iconName: string, heading: string, desc: string): void => {
    headIcon.textContent = iconName;
    title.textContent = heading;
    description.textContent = desc;
    description.hidden = desc === "";
  };

  const show = (menu: Menu): void => {
    const found = findItem(menu, itemId);
    panel.classList.toggle("fn-denied", !found);
    if (!found) {
      crumbArea.hidden = crumbItem.hidden = true;
      head("lock", strings.noAccess, strings.noAccessText(menu.role));
      content.replaceChildren();
      return;
    }
    const { area, item } = found;
    crumbArea.textContent = area.title;
    crumbItem.textContent = item.title;
    crumbArea.hidden = crumbItem.hidden = false;
    head(item.icon, item.title, "");
    host.setTitle(item.title, item.icon);
    content.replaceChildren(text("message info", strings.notBuilt, "p"));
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

  head("hourglass_empty", strings.loading, "");
  load();
  return { refresh: load, focus: () => title.focus() };
}
