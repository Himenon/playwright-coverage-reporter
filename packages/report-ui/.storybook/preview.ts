/// <reference types="vite/client" />
import type { Preview } from '@storybook/react-vite';
import '../src/styles.css';

const preview: Preview = {
  parameters: {
    layout: 'fullscreen',
    backgrounds: {
      default: 'github-dark',
      values: [{ name: 'github-dark', value: '#0d1117' }],
    },
  },
};

export default preview;
