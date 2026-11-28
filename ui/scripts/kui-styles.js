// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

// The work of fetch-kui-styles.js, whose comment describes it, as a module that tests can
// run with a stubbed fetch.

import { createHash } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";

const files = ["base-external.css", "components.css"];

// Downloads the stylesheets of Kaizen UI Foundations `version`, checks each against its
// sha256 in the lock file at URL `lockFile` (or, with `updateLock`, records it there), and
// writes kui.css and kui-notices.md into the directory URL `outDir`. A failed download or
// check throws before anything is written.
export async function fetchKuiStyles({ version, lockFile, outDir, updateLock = false }) {
  const lock = JSON.parse(await readFile(lockFile, "utf8"));
  const pins = lock[version];
  if (!pins && !updateLock) {
    throw new Error(
      `kui-styles.lock.json has no pins for Kaizen UI Foundations ${version}: add them with "npm run update-styles-lock" in ui/`,
    );
  }

  const cdn = `https://webassets.nvidia.com/kaizen-ui-foundations/${version}`;
  const downloads = await Promise.all(
    files.map(async (file) => {
      const response = await fetch(`${cdn}/${file}`);
      if (!response.ok) {
        throw new Error(`fetching ${cdn}/${file}: ${response.status} ${response.statusText}`);
      }
      // The pin covers the file as served, before anything below changes it.
      const bytes = new Uint8Array(await response.arrayBuffer());
      return { file, bytes, sha256: createHash("sha256").update(bytes).digest("hex") };
    }),
  );

  if (updateLock) {
    lock[version] = Object.fromEntries(downloads.map(({ file, sha256 }) => [file, sha256]));
    await writeFile(lockFile, `${JSON.stringify(lock, null, 2)}\n`);
  } else {
    for (const { file, sha256 } of downloads) {
      if (sha256 !== pins[file]) {
        throw new Error(`${cdn}/${file} has sha256 ${sha256}, but kui-styles.lock.json pins ${pins[file] ?? "none"}`);
      }
    }
  }

  const parts = downloads.map(({ file, bytes }) => {
    const text = new TextDecoder().decode(bytes);
    const css = text.replace(/@font-face\s*\{[^}]*url\(\s*["']?https?:[^}]*\}/g, "");
    return { file, css: `/* --- ${file}, Kaizen UI Foundations ${version} --- */\n${css}`, notice: leadingNotice(text) };
  });
  await mkdir(outDir, { recursive: true });
  await writeFile(new URL("kui.css", outDir), parts.map((part) => part.css).join("\n\n"));
  await writeFile(
    new URL("kui-notices.md", outDir),
    parts
      .filter((part) => part.notice)
      .map((part) => `### ${part.file}\n\n${part.notice}\n`)
      .join("\n"),
  );
}

// The text of the comment the stylesheet starts with, without its comment markers, or "".
function leadingNotice(css) {
  const match = /^\s*\/\*([\s\S]*?)\*\//.exec(css);
  if (!match) {
    return "";
  }
  return match[1]
    .split("\n")
    .map((line) => line.replace(/^\s*\*+ ?/, "").trimEnd())
    .join("\n")
    .trim();
}
