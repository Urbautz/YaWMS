// Deep links to a record: /?open=<list>&id=<record id>, e.g.
// /?open=base.devicetype&id=665f1c2e9b1d4a0012345678. The app page opens the
// record in a tab of its own (tabs.ts), always in its current version.
//
// The link survives the steps before the app page: the login page reloads
// the same address, and the password and selection pages go on with
// withRecordLink("/").

/** A menu point id (server/internal/auth), naming the list. */
const listPattern = /^[a-z][a-zA-Z0-9]{0,39}\.[a-zA-Z][a-zA-Z0-9_-]{0,39}$/;
/** A record id: hex ObjectIds today, codes perhaps later. */
const idPattern = /^[A-Za-z0-9_.:~-]{1,200}$/;

export interface RecordLink {
  list: string;
  id: string;
}

/** The absolute link that opens record id of list. */
export function recordLink(list: string, id: string): string {
  const url = new URL("/", location.origin);
  url.searchParams.set("open", list);
  url.searchParams.set("id", id);
  return url.href;
}

/** The record link in the current address, if there is a valid one. */
export function currentRecordLink(): RecordLink | undefined {
  const params = new URLSearchParams(location.search);
  const list = params.get("open") ?? "";
  const id = params.get("id") ?? "";
  return listPattern.test(list) && idPattern.test(id) ? { list, id } : undefined;
}

/** The record link of the current address, taken out of it (so a reload does not open it again). */
export function takeRecordLink(): RecordLink | undefined {
  const link = currentRecordLink();
  const url = new URL(location.href);
  if (url.searchParams.has("open") || url.searchParams.has("id")) {
    url.searchParams.delete("open");
    url.searchParams.delete("id");
    history.replaceState(history.state, "", url);
  }
  return link;
}

/** path, with the record link of the current address, if there is one. */
export function withRecordLink(path: string): string {
  const link = currentRecordLink();
  if (!link) return path;
  const url = new URL(path, location.origin);
  url.searchParams.set("open", link.list);
  url.searchParams.set("id", link.id);
  return url.pathname + url.search;
}
