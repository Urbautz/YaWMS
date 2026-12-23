// A modal dialog that shows a secret once, e.g. a user's temporary
// password: the record it belongs to, the secret, Copy and Close. The secret
// is not kept anywhere: closing the dialog removes it from the page.

import { copyText } from "./clipboard.ts";
import { icon } from "./popup.ts";

export const strings = {
  copy: "Copy",
  copied: "Copied",
  close: "Close",
} as const;

let dialogs = 0;

/** Shows secret under heading, for the record what (e.g. "anna · Anna"); resolves when closed. */
export function showSecret(heading: string, what: string, secret: string): Promise<void> {
  const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const uid = `rec-secret-${++dialogs}`;
  const dlg = document.createElement("dialog");
  dlg.className = "rec-secret-dialog";
  dlg.setAttribute("aria-labelledby", `${uid}-title`);
  const form = document.createElement("form");
  form.method = "dialog";
  const h = document.createElement("h2");
  h.id = `${uid}-title`;
  h.textContent = heading;
  const obj = document.createElement("p");
  obj.className = "rec-secret-what";
  obj.textContent = what;
  const value = document.createElement("output");
  value.className = "rec-secret";
  value.textContent = secret;
  const foot = document.createElement("footer");
  foot.className = "rec-secret-foot";
  const copy = document.createElement("button");
  copy.type = "button";
  copy.className = "g-button";
  const copyLabel = document.createElement("span");
  copyLabel.textContent = strings.copy;
  copy.append(icon("content_copy", "icon-sm"), copyLabel);
  copy.addEventListener("click", () => {
    void copyText(secret).then((ok) => {
      if (ok) copyLabel.textContent = strings.copied;
    });
  });
  const close = document.createElement("button");
  close.type = "submit";
  close.className = "primary";
  close.textContent = strings.close;
  foot.append(copy, close);
  form.append(h, obj, value, foot);
  dlg.append(form);
  document.body.append(dlg);
  return new Promise((resolve) => {
    dlg.addEventListener("close", () => {
      dlg.remove();
      back?.focus();
      resolve();
    });
    dlg.showModal();
    close.focus();
  });
}
