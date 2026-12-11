import type { Meta, StoryObj } from '@storybook/react-vite';
import { App } from '../App';
import { mockCoverageData } from './mockData';

const meta: Meta<typeof App> = {
  title: 'Pages/CoverageReportApp',
  component: App,
  decorators: [
    (Story) => {
      window.PWCOV_DATA = mockCoverageData;
      return <Story />;
    },
  ],
};

export default meta;
type Story = StoryObj<typeof App>;

export const DefaultExplorer: Story = {
  decorators: [
    (Story) => {
      window.history.replaceState(null, '', '#/');
      return <Story />;
    },
  ],
};

export const DirectoryScoped: Story = {
  decorators: [
    (Story) => {
      window.history.replaceState(null, '', '#/dir/apps/web/src');
      return <Story />;
    },
  ],
};

export const FileDetailWithLineHighlight: Story = {
  decorators: [
    (Story) => {
      window.history.replaceState(
        null,
        '',
        '#/file/apps/web/src/components/CounterAndAction.tsx?line=6',
      );
      return <Story />;
    },
  ],
};
