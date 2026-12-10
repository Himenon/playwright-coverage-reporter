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

export default defineConfig({
  plugins: [react(), cleanOutDirKeepGitkeep(goAssetsOutDir)],
  base: './',
  build: {
    outDir: goAssetsOutDir,
    emptyOutDir: false,
    sourcemap: false,
    rollupOptions: {
      output: {
        entryFileNames: 'assets/app.js',
        chunkFileNames: 'assets/[name]-[hash].js',
        assetFileNames: 'assets/[name][extname]',
      },
    },
  },
});
