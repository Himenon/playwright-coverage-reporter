import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import react from '@vitejs/plugin-react';
import { defineConfig, type Plugin } from 'vite';

const currentDir = path.dirname(fileURLToPath(import.meta.url));
const goAssetsOutDir = path.resolve(currentDir, '../pwcov/internal/report/assets');

function cleanOutDirKeepGitkeep(outDir: string): Plugin {
  return {
    name: 'clean-outdir-keep-gitkeep',
    buildStart() {
      if (!fs.existsSync(outDir)) return;
      for (const entry of fs.readdirSync(outDir)) {
        if (entry === '.gitkeep') continue;
        fs.rmSync(path.join(outDir, entry), { recursive: true, force: true });
      }
    },
  };
}

/**
 * Rewrites Vite's ES module + crossorigin tags into classic deferred script / stylesheet tags
 * so the built report opens directly via `file://.../coverage/index.html` without CORS errors
 * while remaining fully compatible with HTTP hosting (GitHub Pages, etc.).
 */
function fileProtocolCompatibleHtml(): Plugin {
  return {
    name: 'file-protocol-compatible-html',
    apply: 'build',
    transformIndexHtml: {
      order: 'post',
      handler(html) {
        return html
          .replace(/<script\s+type="module"(?:\s+crossorigin)?\s+src=/g, '<script defer src=')
          .replace(
            /<link\s+rel="stylesheet"\s+crossorigin\s+href=/g,
            '<link rel="stylesheet" href=',
          );
      },
    },
  };
}

export default defineConfig({
  plugins: [react(), cleanOutDirKeepGitkeep(goAssetsOutDir), fileProtocolCompatibleHtml()],
  base: './',
  build: {
    outDir: goAssetsOutDir,
    emptyOutDir: false,
    sourcemap: false,
    modulePreload: false,
    rollupOptions: {
      output: {
        format: 'iife',
        entryFileNames: 'assets/app.js',
        assetFileNames: 'assets/[name][extname]',
      },
    },
  },
});
