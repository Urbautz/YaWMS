// <yawms-combobox>: a "find as you type" dropdown.
//
// Follows the WAI-ARIA combobox pattern (list autocomplete): an input with
// role="combobox" and a listbox. Typing filters the options: every word
// typed must occur in the option's code or name, ignoring case and accents
// ("lag mun" finds "WH-M · Lager München").
//
// Keyboard: ArrowDown/ArrowUp move through the list (and open it), Enter
// takes the highlighted option, Escape closes the list and restores the
// choice. Leaving the field takes an exact match or the only remaining
// option; otherwise the previous choice stays.
//
// Markup: <label for="warehouse">…</label>
//         <yawms-combobox input-id="warehouse" placeholder="…"></yawms-combobox>
// Set .options, read .value (the chosen option's value, "" if none); a
// "change" event fires when the choice changes (not when .value is set).
//
// Optional attributes:
//   icon="warehouse"        a Material Symbols name shown before the text
//   label="Warehouse"       the input's accessible name, where no <label> points to it
//   show="code"             the field shows only the chosen code (the list, and the
//                           field's tooltip, show code and name)
//   initial-value="WH1"     the choice to show until .options are set (e.g. rendered
//   initial-label="…"       by the server, so the field is not empty while options load)
//   initial-short="…"       and the text shown instead of its code (ComboOption.short)

import { fold, matchesAll } from "../core/text.ts";

export interface ComboOption {
  /** The code, e.g. "WH1". */
  value: string;
  /** The name, e.g. "Warehouse 1". */
  label: string;
  /** What is shown instead of the code, e.g. "Any" for "*". */
  short?: string;
}

/** User-visible strings, ready for the i18n catalog. */
const messages = {
  noMatches: "No matches",
} as const;

let nextId = 0;


export class YawmsCombobox extends HTMLElement {
  #input!: HTMLInputElement;
  #list!: HTMLUListElement;
  #options: ComboOption[] = [];
  #value = "";
  #shown: ComboOption[] = [];
  #active = -1;
  #listId = `combo-list-${nextId++}`;

  connectedCallback(): void {
    if (this.#input) return; // moved in the DOM: already built
    this.classList.add("combo");

    const input = document.createElement("input");
    input.type = "text";
    input.id = this.getAttribute("input-id") ?? `combo-input-${nextId++}`;
    input.className = "combo-input";
    input.placeholder = this.getAttribute("placeholder") ?? "";
    input.autocomplete = "off";
    input.spellcheck = false;
    input.setAttribute("autocapitalize", "none");
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-expanded", "false");
    input.setAttribute("aria-controls", this.#listId);
    const label = this.getAttribute("label");
    if (label) input.setAttribute("aria-label", label);

    const icon = document.createElement("span");
    icon.className = "icon combo-icon";
    icon.setAttribute("aria-hidden", "true");
    icon.translate = false;
    icon.textContent = "keyboard_arrow_down";

    const list = document.createElement("ul");
    list.id = this.#listId;
    list.className = "combo-list";
    list.setAttribute("role", "listbox");
    list.hidden = true;

    const lead = this.getAttribute("icon");
    if (lead) {
      const el = document.createElement("span");
      el.className = "icon combo-lead";
      el.setAttribute("aria-hidden", "true");
      el.translate = false;
      el.textContent = lead;
      this.classList.add("combo-has-icon");
      this.append(el);
    }

    this.append(input, icon, list);
    this.#input = input;
    this.#list = list;

    input.addEventListener("focus", () => input.select());
    // A click on the input opens the list; one on its label, which the
    // browser passes on to the input as a click, only focuses it.
    let pressed = false;
    input.addEventListener("pointerdown", () => (pressed = true));
    input.addEventListener("click", () => {
      if (pressed) this.#open("");
      pressed = false;
    });
    input.addEventListener("input", () => this.#open(input.value));
    input.addEventListener("keydown", (ev) => this.#onKey(ev));
    input.addEventListener("blur", () => this.#commit());
    // The input's own "change" (fired on blur after typing) must not bubble:
    // listeners get only this element's "change", when the choice changes.
    input.addEventListener("change", (ev) => ev.stopPropagation());
    icon.addEventListener("mousedown", (ev) => {
      ev.preventDefault();
      if (input.disabled) return;
      input.focus();
      if (list.hidden) this.#open("");
      else this.#close();
    });
    // mousedown, not click: the input must keep the focus.
    list.addEventListener("mousedown", (ev) => {
      ev.preventDefault();
      const li = (ev.target as Element).closest<HTMLLIElement>("li[data-index]");
      const opt = li && this.#shown[Number(li.dataset.index)];
      if (opt) this.#choose(opt);
    });

    const initial = this.getAttribute("initial-value");
    if (initial && this.#options.length === 0) {
      const short = this.getAttribute("initial-short");
      this.#options = [{ value: initial, label: this.getAttribute("initial-label") ?? "", ...(short ? { short } : {}) }];
      this.#value = initial;
    }
    this.#showValue();
  }

  /** The options, in display order. A value that is no longer among them is cleared. */
  get options(): readonly ComboOption[] {
    return this.#options;
  }
  set options(opts: readonly ComboOption[]) {
    this.#options = [...opts];
    if (!this.#options.some((o) => o.value === this.#value)) this.#value = "";
    this.#showValue();
    if (this.#list && !this.#list.hidden) this.#open(this.#input.value);
  }

  /** The chosen option's value, "" if none. Setting an unknown value clears the choice. */
  get value(): string {
    return this.#value;
  }
  set value(v: string) {
    this.#value = this.#options.some((o) => o.value === v) ? v : "";
    this.#showValue();
  }

  get disabled(): boolean {
    return this.#input?.disabled ?? false;
  }
  set disabled(on: boolean) {
    if (this.#input) this.#input.disabled = on;
    if (on) this.#close();
  }

  /** Focuses the field and opens the list with all options. */
  openList(): void {
    if (!this.#input || this.#input.disabled) return;
    this.#input.focus();
    this.#open("");
  }

  /** The inner input, e.g. to focus it or mark it invalid. */
  get input(): HTMLInputElement {
    return this.#input;
  }

  #text(o: ComboOption): string {
    const code = o.short ?? o.value;
    return o.label ? `${code} · ${o.label}` : code;
  }

  /** What the field shows for o: its code and name, or with show="code" the code. */
  #shownText(o: ComboOption): string {
    return this.getAttribute("show") === "code" ? (o.short ?? o.value) : this.#text(o);
  }

  #showValue(): void {
    if (!this.#input) return;
    const opt = this.#options.find((o) => o.value === this.#value);
    this.#input.value = opt ? this.#shownText(opt) : "";
    this.#input.title = opt ? this.#text(opt) : ""; // the full text, where the field cuts it off or shows the code only
  }

  #matches(query: string): ComboOption[] {
    return this.#options.filter((o) => matchesAll(query, o.short ?? o.value, o.label));
  }

  #open(query: string): void {
    if (this.#input.disabled) return;
    // The text of the current choice shows everything, not just itself.
    const current = this.#options.find((o) => o.value === this.#value);
    this.#shown = current && query === this.#shownText(current) ? this.#options : this.#matches(query);
    const selected = this.#shown.findIndex((o) => o.value === this.#value);
    this.#active = selected >= 0 ? selected : this.#shown.length > 0 ? 0 : -1;
    this.#render();
    this.#list.hidden = false;
    this.#input.setAttribute("aria-expanded", "true");
  }

  #close(): void {
    if (!this.#list) return;
    this.#list.hidden = true;
    this.#active = -1;
    this.#input.setAttribute("aria-expanded", "false");
    this.#input.removeAttribute("aria-activedescendant");
  }

  #render(): void {
    this.#list.replaceChildren();
    if (this.#shown.length === 0) {
      const li = document.createElement("li");
      li.className = "combo-empty";
      li.setAttribute("role", "presentation");
      li.textContent = messages.noMatches;
      this.#list.append(li);
    }
    this.#shown.forEach((o, i) => {
      const li = document.createElement("li");
      li.id = `${this.#listId}-${i}`;
      li.dataset.index = String(i);
      li.setAttribute("role", "option");
      li.setAttribute("aria-selected", String(o.value === this.#value));
      const code = document.createElement("span");
      code.className = "combo-code";
      code.textContent = o.short ?? o.value;
      const name = document.createElement("span");
      name.className = "combo-name";
      name.textContent = o.label;
      li.append(code, name);
      this.#list.append(li);
    });
    this.#highlight();
  }

  #highlight(): void {
    for (const li of this.#list.querySelectorAll("li[data-index]")) {
      li.classList.toggle("active", Number((li as HTMLElement).dataset.index) === this.#active);
    }
    const active = this.#active >= 0 ? this.#list.querySelector(`#${this.#listId}-${this.#active}`) : null;
    if (active) {
      this.#input.setAttribute("aria-activedescendant", active.id);
      active.scrollIntoView({ block: "nearest" });
    } else {
      this.#input.removeAttribute("aria-activedescendant");
    }
  }

  #onKey(ev: KeyboardEvent): void {
    const open = !this.#list.hidden;
    switch (ev.key) {
      case "ArrowDown":
        ev.preventDefault();
        if (!open) this.#open("");
        else if (this.#active < this.#shown.length - 1) {
          this.#active++;
          this.#highlight();
        }
        break;
      case "ArrowUp":
        ev.preventDefault();
        if (open && this.#active > 0) {
          this.#active--;
          this.#highlight();
        }
        break;
      case "Enter": {
        const opt = open ? this.#shown[this.#active] : undefined;
        if (opt) {
          ev.preventDefault(); // take the option, don't submit the form
          this.#choose(opt);
        }
        break;
      }
      case "Escape":
        if (open) {
          ev.preventDefault();
          this.#close();
          this.#showValue();
        }
        break;
    }
  }

  /** On leaving the field: an exact match or the only remaining option is taken; otherwise the choice stays. */
  #commit(): void {
    const text = fold(this.#input.value.trim());
    const exact = this.#options.find(
      (o) => fold(o.value) === text || fold(o.label) === text || fold(this.#text(o)) === text || fold(this.#shownText(o)) === text,
    );
    const only = this.#matches(this.#input.value);
    const opt = exact ?? (text !== "" && only.length === 1 ? only[0] : undefined);
    this.#close();
    if (opt) this.#choose(opt);
    else this.#showValue();
  }

  #choose(opt: ComboOption): void {
    const changed = opt.value !== this.#value;
    this.#value = opt.value;
    this.#showValue();
    this.#close();
    if (changed) this.dispatchEvent(new Event("change", { bubbles: true }));
  }
}

if (!customElements.get("yawms-combobox")) {
  customElements.define("yawms-combobox", YawmsCombobox);
}
