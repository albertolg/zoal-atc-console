import {build} from "esbuild";
import path from "node:path";
import {fileURLToPath} from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "..");
const staticDir = path.resolve(root, "../static");

// The radar board. The pilot's guide is not built here: it is published from
// the plugin repository to GitHub Pages, and /docs redirects there.
await build({
  entryPoints: {dashboard: path.join(root, "src/main.tsx")},
  outdir: staticDir,
  bundle: true,
  format: "iife",
  target: "es2020",
  minify: true,
  jsx: "automatic",
  logLevel: "warning",
  legalComments: "none",
  define: {"process.env.NODE_ENV": '"production"'},
  loader: {".png": "dataurl", ".svg": "dataurl", ".woff2": "dataurl"},
});