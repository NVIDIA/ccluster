// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

// Fetches the Kaizen UI stylesheets for the installed @nvidia/foundations-react-core
// version into src/generated/kui.css, which src/styles.css imports. Kaizen publishes its
// CSS only to NVIDIA's CDN; bundling it keeps ccluster server self-contained, as its
// Content-Security-Policy allows nothing from another origin.
//
// base-external.css is Kaizen's base for open-source projects: base.css carries NVIDIA
// Sans and proprietary icons that only NVIDIA-licensed projects may ship. Its @font-face
// rules that load fonts from the CDN are dropped, so text falls back to local fonts.
//
// A stylesheet's leading comment is its license notice: base-external.css's says the NVIDIA
// GUI Icons embedded in it are CC-BY-4.0. The minifier drops comments, so the notices are
// also written to src/generated/kui-notices.md, which vite.config.ts appends to the
// build's THIRD_PARTY_LICENSES.md.
//
// Each file must match the sha256 that ../kui-styles.lock.json pins for it at the installed
// Kaizen version, or the script fails before writing anything, so a file changed on the CDN
// cannot reach the bundle unnoticed. With --update-lock (npm run update-styles-lock) it pins
// the files the CDN serves instead. kui-styles.js does the work, so that tests can import it.

import { readFile } from "node:fs/promises";
import { argv } from "node:process";
import { fetchKuiStyles } from "./kui-styles.js";

const { version } = JSON.parse(
  await readFile(new URL("../node_modules/@nvidia/foundations-react-core/package.json", import.meta.url), "utf8"),
);
const updateLock = argv.includes("--update-lock");
await fetchKuiStyles({
  version,
  lockFile: new URL("../kui-styles.lock.json", import.meta.url),
  outDir: new URL("../src/generated/", import.meta.url),
  updateLock,
});
if (updateLock) {
  console.log(`Pinned the Kaizen UI Foundations ${version} stylesheets in kui-styles.lock.json`);
}
console.log(`Wrote src/generated/kui.css from Kaizen UI Foundations ${version}`);
