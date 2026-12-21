// Small DOM helpers shared by all pages.

/** Returns the element with the given id, checking that it exists and has the expected type. */
export function byId<T extends Element>(id: string, type: abstract new () => T): T {
  const el = document.getElementById(id);
  if (!(el instanceof type)) {
    throw new Error(`#${id} is missing or not a ${type.name}`);
  }
  return el;
}

/** Returns the first descendant of root matching selector, which must exist and have the expected type. */
export function query<T extends Element>(root: ParentNode, selector: string, type: abstract new () => T): T {
  const el = root.querySelector(selector);
  if (!(el instanceof type)) {
    throw new Error(`${selector} is missing or not a ${type.name}`);
  }
  return el;
}
