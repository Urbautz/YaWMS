// Builds the web front end into dist/, which the yawms binary embeds
// (web/embed.go):
//
//   public/**                  copied as is (HTML, favicon, text font + its OFL license)
//   src/login/login.ts   ->    dist/assets/login.js   (bundled ES module)
//   src/login/login.css  ->    dist/assets/login.css  (bundled, @imports inlined; the card pages:
//                              login, password, select)
//   src/app/app.css      ->    dist/assets/app.css    (the app pages: main menu and content)
//   src/password/password.ts -> dist/assets/password.js
//   src/select/select.ts ->    dist/assets/select.js
//   src/home/home.ts     ->    dist/assets/home.js    (home page, with the main menu)
//   material-symbols (npm) ->  dist/assets/fonts/     (icon font + its Apache-2.0 license, and
//                              material-symbols-names.json: the names of its icons, for the
//                              icon picker, src/grid/iconpicker.ts)
//
// Type checking is separate: npm run build runs tsc --noEmit first.
//
//   node build.mjs           production build (minified)
//   node build.mjs --dev     development build (readable, with source maps)
//   node build.mjs --watch   development build, rebuilt on every change in src/
//                            (public/ is copied once at start)

import { cpSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import * as esbuild from "esbuild";

// Icon font: only the Outlined family of Material Symbols (a variable font:
// icons.css fills them) and only WOFF2, which every target browser supports.
// The license travels with the font, so every build (and the binary that
// embeds it) carries it.
const iconFont = "node_modules/material-symbols/material-symbols-outlined.woff2";
const iconLicense = "node_modules/material-symbols/LICENSE";
// The names of the font's icons: the package has them only as a type.
const iconTypes = "node_modules/material-symbols/index.d.ts";

const watch = process.argv.includes("--watch");
const dev = watch || process.argv.includes("--dev");

/** @type {import("esbuild").BuildOptions} */
const options = {
  entryPoints: [
    { in: "src/login/login.ts", out: "assets/login" },
    { in: "src/login/login.css", out: "assets/login" },
    { in: "src/app/app.css", out: "assets/app" },
    { in: "src/password/password.ts", out: "assets/password" },
    { in: "src/select/select.ts", out: "assets/select" },
    { in: "src/home/home.ts", out: "assets/home" },
  ],
  outdir: "dist",
  bundle: true,
  format: "esm",
  // Browsers with native CSS nesting; esbuild lowers anything newer.
  target: ["chrome120", "edge120", "firefox121", "safari17.2"],
  minify: !dev,
  sourcemap: dev ? "linked" : false,
  legalComments: "none",
  // Absolute URLs in CSS (e.g. the icon font) point at files that are already
  // in dist/, so esbuild leaves them alone.
  external: ["/assets/*"],
  logLevel: "info",
};

rmSync("dist", { recursive: true, force: true });
cpSync("public", "dist", { recursive: true });
mkdirSync("dist/assets/fonts", { recursive: true });
cpSync(iconFont, "dist/assets/fonts/material-symbols.woff2");
cpSync(iconLicense, "dist/assets/fonts/LICENSE-material-symbols.txt");
const iconNames = [...readFileSync(iconTypes, "utf8").matchAll(/^\s*"([a-z0-9_]+)",?$/gm)].map((m) => m[1]);
if (iconNames.length < 1000) throw new Error(`${iconTypes}: only ${iconNames.length} icon names found`);
writeFileSync("dist/assets/fonts/material-symbols-names.json", JSON.stringify(iconNames));

if (watch) {
  const ctx = await esbuild.context(options);
  await ctx.watch();
} else {
  await esbuild.build(options);
}
