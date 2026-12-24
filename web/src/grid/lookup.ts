// Find as you type for an input of the detail panel: a list of suggestions
// under it. Typing filters them, ArrowDown and ArrowUp go through them,
// Enter or a click takes one (Enter also takes the only one left); Escape
// closes the list. Suggestions that cannot be chosen are shown greyed out.
//
//   attachLookup   a reference field: the records it may name, by code or
//                  name (DataSource.targets); the typed code can also stay
//                  as it is, the server checks it.
//   attachChoices  a choice or status field: its values by title. Leaving
//                  the input takes the value whose title was typed, else the
//                  value goes back; an empty input means no value.
//   attachMultiple a codes field: one value after the other.

import type { Target } from "./types.ts";

export const strings = {
  none: "No matching records",
  noValues: "No matching values",
} as const;

/** One suggestion: value is what is taken, label what is shown (and typed), hint shown after it. */
export interface Suggestion {
  value: string;
  label: string;
  hint?: string;
  /** Shown, but cannot be chosen. */
  disabled?: boolean;
}

/** Adds the suggestions of a reference field to input, in box; pick gets the chosen code. */
export function attachLookup(box: HTMLElement, input: HTMLInputElement, load: (search: string, signal: AbortSignal) => Promise<Target[]>, pick: (code: string) => void): void {
  attachSuggestions(
    box,
    input,
    async (search, signal) => (await load(search, signal)).map((t) => ({ value: t.code, label: t.code, hint: t.name })),
    (s) => {
      input.value = s.value;
      pick(s.value);
    },
    strings.none,
  );
}

/**
 * Makes input a find-as-you-type choice of the values options() returns:
 * it shows the label of current() and gives pick the chosen value, or null
 * for an emptied input.
 */
export function attachChoices(box: HTMLElement, input: HTMLInputElement, options: () => Suggestion[], current: () => string | null, pick: (value: string | null) => void): void {
  const labelOf = (v: string | null) => (v === null ? "" : (options().find((o) => o.value === v)?.label ?? v));
  input.value = labelOf(current());
  input.addEventListener("focus", () => input.select());
  input.addEventListener("change", () => {
    const text = input.value.trim().toLowerCase();
    if (text === "") {
      pick(null);
      return;
    }
    const found = options().find((o) => !o.disabled && o.label.toLowerCase() === text);
    if (found) pick(found.value);
    input.value = labelOf(current());
  });
  attachSuggestions(
    box,
    input,
    async (search) => {
      const s = search.toLowerCase();
      return options().filter((o) => s === "" || o.label.toLowerCase().includes(s) || o.value.toLowerCase().includes(s));
    },
    (o) => {
      input.value = o.label;
      pick(o.value);
    },
    strings.noValues,
  );
}

/**
 * Adds suggestions to the input of a list of values (a codes field): load
 * gives them for the typed text, add gets the one taken. The input is
 * emptied for the next value.
 */
export function attachMultiple(box: HTMLElement, input: HTMLInputElement, load: (search: string, signal: AbortSignal) => Promise<Suggestion[]>, add: (value: string) => void): void {
  attachSuggestions(
    box,
    input,
    load,
    (s) => {
      input.value = "";
      add(s.value);
    },
    strings.noValues,
  );
}

function attachSuggestions(
  box: HTMLElement,
  input: HTMLInputElement,
  load: (search: string, signal: AbortSignal) => Promise<Suggestion[]>,
  take: (s: Suggestion) => void,
  none: string,
): void {
  const list = document.createElement("ul");
  list.className = "fb-suggest";
  list.id = `lookup-${Math.random().toString(36).slice(2, 9)}`;
  list.setAttribute("role", "listbox");
  list.popover = "manual"; // in the top layer, so the scrolling panel does not clip it
  input.setAttribute("role", "combobox");
  input.setAttribute("aria-autocomplete", "list");
  input.setAttribute("aria-expanded", "false");
  input.setAttribute("aria-controls", list.id);
  box.append(list);

  let items: Suggestion[] = [];
  let highlighted = -1;
  let abort: AbortController | undefined;
  let timer = 0;

  const isOpen = () => list.matches(":popover-open");
  const place = () => {
    const r = input.getBoundingClientRect();
    const h = list.offsetHeight;
    const below = window.innerHeight - r.bottom;
    const top = below >= h + 4 || below >= r.top ? r.bottom + 2 : r.top - h - 2;
    list.style.minWidth = `${Math.max(240, r.width)}px`;
    list.style.left = `${Math.max(4, Math.min(r.left, window.innerWidth - list.offsetWidth - 4))}px`;
    list.style.top = `${Math.max(4, top)}px`;
  };
  const follow = (ev: Event) => {
    if (!input.isConnected) close();
    else if (isOpen() && ev.target !== list) place();
  };
  const close = () => {
    clearTimeout(timer);
    abort?.abort();
    if (isOpen()) list.hidePopover();
    window.removeEventListener("scroll", follow, true);
    window.removeEventListener("resize", follow);
    input.setAttribute("aria-expanded", "false");
    input.removeAttribute("aria-activedescendant");
  };
  const choose = (s: Suggestion) => {
    take(s);
    close();
  };
  /** The next item that can be chosen from i in direction dir; i itself if there is none. */
  const step = (i: number, dir: 1 | -1) => {
    for (let k = i + dir; k >= 0 && k < items.length; k += dir) if (!items[k]!.disabled) return k;
    return i;
  };
  const render = () => {
    list.replaceChildren();
    if (items.length === 0) {
      const li = document.createElement("li");
      li.className = "fb-suggest-empty";
      li.textContent = none;
      list.append(li);
    }
    items.forEach((s, i) => {
      const li = document.createElement("li");
      li.id = `${list.id}-${i}`;
      li.setAttribute("role", "option");
      li.setAttribute("aria-selected", String(i === highlighted));
      if (s.disabled) li.setAttribute("aria-disabled", "true");
      li.className = s.disabled ? "fb-off" : i === highlighted ? "fb-hl" : "";
      const label = document.createElement("span");
      label.textContent = s.label;
      li.append(label);
      if (s.hint) {
        const hint = document.createElement("span");
        hint.className = "fb-count";
        hint.textContent = s.hint;
        li.append(hint);
      }
      li.addEventListener("pointerdown", (ev) => {
        ev.preventDefault(); // keep the focus in the input
        if (!s.disabled) choose(s);
      });
      list.append(li);
    });
    if (highlighted >= 0) {
      input.setAttribute("aria-activedescendant", `${list.id}-${highlighted}`);
      list.children[highlighted]?.scrollIntoView({ block: "nearest" });
    } else input.removeAttribute("aria-activedescendant");
  };
  const search = (text: string) => {
    abort?.abort();
    abort = new AbortController();
    const { signal } = abort;
    load(text, signal).then(
      (found) => {
        if (signal.aborted || document.activeElement !== input) return;
        items = found;
        highlighted = -1;
        if (!isOpen()) {
          list.showPopover();
          window.addEventListener("scroll", follow, true);
          window.addEventListener("resize", follow);
          input.setAttribute("aria-expanded", "true");
        }
        render();
        place();
      },
      () => undefined, // no suggestions; typing still works
    );
  };
  // A click on the input opens the list; one on its label, which the
  // browser passes on to the input as a click, only focuses it.
  let pressed = false;
  input.addEventListener("pointerdown", () => (pressed = true));
  input.addEventListener("click", () => {
    if (pressed && !isOpen()) search("");
    pressed = false;
  });
  input.addEventListener("input", () => {
    clearTimeout(timer);
    timer = window.setTimeout(() => search(input.value.trim()), 200);
  });
  input.addEventListener("blur", close);
  input.addEventListener("keydown", (ev) => {
    if (ev.altKey || ev.ctrlKey || ev.metaKey) return;
    const usable = items.filter((s) => !s.disabled);
    if (ev.key === "ArrowDown") {
      ev.preventDefault();
      if (!isOpen()) return search("");
      highlighted = step(highlighted, 1);
      render();
    } else if (ev.key === "ArrowUp" && isOpen()) {
      ev.preventDefault();
      highlighted = step(highlighted, -1);
      render();
    } else if (ev.key === "Enter" && isOpen() && (items[highlighted] || usable.length === 1)) {
      ev.preventDefault();
      choose(items[highlighted] ?? usable[0]!);
    } else if (ev.key === "Escape" && isOpen()) {
      ev.preventDefault();
      ev.stopPropagation();
      close();
    }
  });
}
