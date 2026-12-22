import assert from "node:assert/strict";
import { test } from "node:test";
import { firstScale, maxImageSize, nameFor, nextScale, targetType } from "./imagescale.ts";

const MB = 1024 * 1024;

test("the format stays, where browsers can write it", () => {
  assert.equal(targetType("image/png"), "image/png");
  assert.equal(targetType("image/jpeg"), "image/jpeg");
  assert.equal(targetType("image/webp"), "image/webp");
  assert.equal(targetType("image/gif"), "image/png");
  assert.equal(targetType("image/bmp"), "image/png");
});

test("the name follows the type written", () => {
  assert.equal(nameFor("photo.png", "image/png"), "photo.png");
  assert.equal(nameFor("photo.PNG", "image/png"), "photo.PNG");
  assert.equal(nameFor("photo.jpeg", "image/jpeg"), "photo.jpeg");
  assert.equal(nameFor("a.b.gif", "image/png"), "a.b.png");
  assert.equal(nameFor("photo", "image/jpeg"), "photo.jpg");
});

test("first scale", () => {
  // A PNG loses pixels at once, a JPEG is compressed anew at full size first.
  assert.equal(firstScale("image/png", 2000, 1000, 20 * MB, maxImageSize), 0.5);
  assert.equal(firstScale("image/jpeg", 4000, 3000, 20 * MB, maxImageSize), 1);
  // Never more pixels than every browser's canvas can hold.
  const s = firstScale("image/jpeg", 12000, 9000, 20 * MB, maxImageSize);
  assert.ok(12000 * s * 9000 * s <= 4096 * 4096 + 1);
});

test("the next scale always shrinks, and faster the more is over", () => {
  assert.ok(nextScale(1, 5.01 * MB, maxImageSize) <= 0.9);
  assert.ok(nextScale(1, 20 * MB, maxImageSize) < 0.5);
  assert.ok(nextScale(0.5, 6 * MB, maxImageSize) < 0.5);
});
