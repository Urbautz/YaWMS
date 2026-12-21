import assert from "node:assert/strict";
import { test } from "node:test";
import { currentRecordLink, recordLink, takeRecordLink, withRecordLink } from "./deeplink.ts";

/** Puts the page at href; history.replaceState moves it, as in a browser. */
function at(href: string): void {
  const g = globalThis as unknown as { location: URL; history: { state: unknown; replaceState(s: unknown, t: string, u: URL | string): void } };
  g.location = new URL(href);
  g.history = {
    state: null,
    replaceState: (_s, _t, u) => {
      g.location = new URL(String(u), g.location.href);
    },
  };
}

test("record links: built, read, kept through the steps, taken out", () => {
  at("https://wms.example:8443/");
  const link = recordLink("base.devicetype", "665f1c2e9b1d4a0012345678");
  assert.equal(link, "https://wms.example:8443/?open=base.devicetype&id=665f1c2e9b1d4a0012345678");

  at(link);
  assert.deepEqual(currentRecordLink(), { list: "base.devicetype", id: "665f1c2e9b1d4a0012345678" });
  assert.equal(withRecordLink("/"), "/?open=base.devicetype&id=665f1c2e9b1d4a0012345678");

  at(`${link}&password=changed`);
  assert.deepEqual(takeRecordLink(), { list: "base.devicetype", id: "665f1c2e9b1d4a0012345678" });
  assert.equal(location.search, "?password=changed", "only the link is taken out");
  assert.equal(takeRecordLink(), undefined, "a reload does not open it again");

  // Invalid parts are ignored, and taken out all the same.
  for (const bad of ["?open=Base.user&id=1", "?open=base.user&id=a%20b", "?open=base.user", "?id=1", "?open=base.user&id="]) {
    at(`https://wms.example/${bad}`);
    assert.equal(currentRecordLink(), undefined, bad);
    assert.equal(withRecordLink("/"), "/", bad);
    assert.equal(takeRecordLink(), undefined, bad);
    assert.equal(location.search, "", bad);
  }
});
