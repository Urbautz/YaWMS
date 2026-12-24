import assert from "node:assert/strict";
import { test } from "node:test";
import { matchIcons } from "./iconpicker.ts";

const all = ["box", "inbox", "pallet", "shopping_cart", "add_shopping_cart", "local_shipping", "package_2"];

test("matchIcons: nothing searched keeps all, in order", () => {
  assert.deepEqual(matchIcons(all, "  "), all);
});

test("matchIcons: the name, then names starting with it, then the rest", () => {
  assert.deepEqual(matchIcons(all, "box"), ["box", "inbox"]);
  assert.deepEqual(matchIcons(all, "SHOP"), ["shopping_cart", "add_shopping_cart"]);
});

test("matchIcons: every word must be part of the name", () => {
  assert.deepEqual(matchIcons(all, "cart shop"), ["add_shopping_cart", "shopping_cart"]);
  assert.deepEqual(matchIcons(all, "shopping cart"), ["shopping_cart", "add_shopping_cart"]);
  assert.deepEqual(matchIcons(all, "local_truck"), []);
});
