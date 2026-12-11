import type { StorybookConfig } from '@storybook/react-vite';

const config: StorybookConfig = {
  stories: ['../src/**/*.stories.@(ts|tsx)'],
  framework: '@storybook/react-vite',
  viteFinal(viteConfig) {
    // Strip Go-embed build plugins and IIFE overrides when running Storybook.
    const plugins = (viteConfig.plugins ?? []).filter((p) => {
      if (!p || typeof p !== 'object' || !('name' in p)) return true;
      return p.name !== 'clean-outdir-keep-gitkeep' && p.name !== 'file-protocol-compatible-html';
    });
    return {
      ...viteConfig,
      base: undefined,
      plugins,
      build: {
        ...viteConfig.build,
        outDir: 'storybook-static',
        rollupOptions: undefined,
      },
    };
  },
};

export default config;
