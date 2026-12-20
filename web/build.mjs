// Builds the web front end into dist/, which the yawms binary embeds
// (web/embed.go):
//
//   public/**                  copied as is (HTML, icons)
//   src/login/login.ts   ->    dist/assets/login.js   (bundled ES module)
//   src/login/login.css  ->    dist/assets/login.css  (bundled, @imports inlined)
//
// Type checking is separate: npm run build runs tsc --noEmit first.
//
//   node build.mjs           production build (minified)
//   node build.mjs --dev     development build (readable, with source maps)
//   node build.mjs --watch   development build, rebuilt on every change in src/
//                            (public/ is copied once at start)

import { cpSync, rmSync } from "node:fs";
import * as esbuild from "esbuild";

const watch = process.argv.includes("--watch");
const dev = watch || process.argv.includes("--dev");

/** @type {import("esbuild").BuildOptions} */
const options = {
  entryPoints: [
    { in: "src/login/login.ts", out: "assets/login" },
    { in: "src/login/login.css", out: "assets/login" },
  ],
  outdir: "dist",
  bundle: true,
  format: "esm",
  // Browsers with native CSS nesting; esbuild lowers anything newer.
  target: ["chrome120", "edge120", "firefox121", "safari17.2"],
  minify: !dev,
  sourcemap: dev ? "linked" : false,
  legalComments: "none",
  logLevel: "info",
};

rmSync("dist", { recursive: true, force: true });
cpSync("public", "dist", { recursive: true });

if (watch) {
  const ctx = await esbuild.context(options);
  await ctx.watch();
} else {
  await esbuild.build(options);
}
