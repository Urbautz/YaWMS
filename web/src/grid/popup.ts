// A small popup menu (WAI-ARIA menu pattern) for the grid's column menu,
// the column chooser and the filter bar: opens below an anchor button (or,
// as a context menu, at a point), ArrowUp/ArrowDown/Home/End move,
// Enter/Space choose, Escape or a click elsewhere closes it and returns the
// focus to the anchor (unless the chosen entry moved it elsewhere).

export interface MenuEntry {
  label: string;
  icon?: string;
  /** Draw the icon as an outline (.icon-outline). */
  iconOutline?: boolean;
  /** A checkbox entry (menuitemcheckbox) with this state. */
  checked?: boolean;
  disabled?: boolean;
  /** Keep the menu open after choosing (for checkbox lists). */
  keepOpen?: boolean;
  run: () => void;
}

/** A separator line. */
export const separator = "-" as const;

let current: { el: HTMLElement; close: (focusAnchor: boolean) => void } | undefined;

/** Closes the open menu, if any. */
export function closeMenu(): void {
  current?.close(false);
}

/**
 * Opens a menu of entries below anchor; with at, at that point (a context
 * menu: anchor only gets the focus back).
 */
export function openMenu(anchor: HTMLElement, entries: readonly (MenuEntry | typeof separator)[], label: string, at?: { x: number; y: number }): void {
  closeMenu();
  const menu = document.createElement("div");
  menu.className = "g-menu";
  menu.setAttribute("role", "menu");
  menu.setAttribute("aria-label", label);
  menu.tabIndex = -1;

  const items: HTMLElement[] = [];
  const build = () => {
    menu.replaceChildren();
    items.length = 0;
    for (const e of entries) {
      if (e === separator) {
        const hr = document.createElement("div");
        hr.className = "g-menu-sep";
        hr.setAttribute("role", "separator");
        menu.append(hr);
        continue;
      }
      const item = document.createElement("div");
      item.className = "g-menu-item";
      item.tabIndex = -1;
      item.setAttribute("role", e.checked === undefined ? "menuitem" : "menuitemcheckbox");
      if (e.checked !== undefined) item.setAttribute("aria-checked", String(e.checked));
      if (e.disabled) item.setAttribute("aria-disabled", "true");
      const ic = document.createElement("span");
      ic.className = e.iconOutline ? "icon icon-sm icon-outline" : "icon icon-sm";
      ic.setAttribute("aria-hidden", "true");
      ic.translate = false;
      ic.textContent = e.checked === undefined ? (e.icon ?? "") : e.checked ? "check_box" : "check_box_outline_blank";
      const text = document.createElement("span");
      text.textContent = e.label;
      item.append(ic, text);
      const choose = () => {
        if (e.disabled) return;
        if (e.checked !== undefined) e.checked = !e.checked;
        e.run();
        if (e.keepOpen) {
          const i = items.indexOf(item);
          build();
          items[i]?.focus();
        } else close(true);
      };
      item.addEventListener("click", choose);
      item.addEventListener("keydown", (ev) => {
        if (ev.key === "Enter" || ev.key === " ") {
          ev.preventDefault();
          choose();
        }
      });
      items.push(item);
      menu.append(item);
    }
  };
  build();

  menu.addEventListener("keydown", (ev) => {
    const i = items.indexOf(document.activeElement as HTMLElement);
    let to = -1;
    switch (ev.key) {
      case "ArrowDown":
        to = (i + 1) % items.length;
        break;
      case "ArrowUp":
        to = (i - 1 + items.length) % items.length;
        break;
      case "Home":
        to = 0;
        break;
      case "End":
        to = items.length - 1;
        break;
      case "Escape":
        ev.preventDefault();
        ev.stopPropagation();
        close(true);
        return;
      case "Tab":
        close(false);
        return;
      default:
        return;
    }
    ev.preventDefault();
    items[to]?.focus();
  });

  const onDown = (ev: PointerEvent) => {
    // A context menu closes on any click outside it, also in its anchor (the grid).
    if (!menu.contains(ev.target as Node) && (at !== undefined || !anchor.contains(ev.target as Node))) close(false);
  };
  const close = (focusAnchor: boolean) => {
    if (current?.el !== menu) return;
    current = undefined;
    document.removeEventListener("pointerdown", onDown, true);
    window.removeEventListener("resize", onResize);
    // The focus goes back only if it is still in the menu: an entry that
    // opened something (a panel, a dialog) keeps it there.
    const stillHere = menu.contains(document.activeElement) || document.activeElement === document.body;
    menu.remove();
    if (!at) anchor.setAttribute("aria-expanded", "false");
    if (focusAnchor && stillHere) anchor.focus({ preventScroll: true });
  };
  const onResize = () => close(false);

  // Beside the anchor's modal dialog, the menu could neither be seen nor used.
  (anchor.closest("dialog[open]") ?? document.body).append(menu);
  const r = at ? new DOMRect(at.x, at.y, 0, 0) : anchor.getBoundingClientRect();
  const w = menu.offsetWidth;
  const h = menu.offsetHeight;
  const gap = at ? 0 : 4;
  const left = Math.max(4, Math.min(r.left, window.innerWidth - w - 4));
  const top = r.bottom + h + gap > window.innerHeight ? Math.max(4, r.top - h - gap) : r.bottom + gap;
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;
  if (!at) {
    anchor.setAttribute("aria-haspopup", "menu");
    anchor.setAttribute("aria-expanded", "true");
  }
  document.addEventListener("pointerdown", onDown, true);
  window.addEventListener("resize", onResize);
  current = { el: menu, close };
  (items.find((it) => it.getAttribute("aria-disabled") !== "true") ?? menu).focus();
}

/** A Material icon span. */
export function icon(name: string, cls = ""): HTMLSpanElement {
  const s = document.createElement("span");
  s.className = cls ? `icon ${cls}` : "icon";
  s.setAttribute("aria-hidden", "true");
  s.translate = false;
  s.textContent = name;
  return s;
}

/** A button with an icon and an accessible label (shown as tooltip when there is no text). */
export function iconButton(name: string, label: string, cls = "g-icon-button", text = ""): HTMLButtonElement {
  const b = document.createElement("button");
  b.type = "button";
  b.className = cls;
  b.append(icon(name, "icon-sm"));
  if (text) {
    // btn-text: hidden on narrow screens, where the title names the button.
    const t = document.createElement("span");
    t.className = "btn-text";
    t.textContent = text;
    b.append(t);
  } else {
    b.setAttribute("aria-label", label);
  }
  b.title = label;
  return b;
}
