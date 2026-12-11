import type { Meta, StoryObj } from '@storybook/react-vite';
import { FileTree } from '../components/FileTree';
import { DEFAULT_ROUTE_STATE } from '../router';
import { mockCoverageData } from './mockData';

const meta: Meta<typeof FileTree> = {
  title: 'Components/FileTree',
  component: FileTree,
  decorators: [
    (Story) => (
      <div style={{ height: '600px', display: 'flex' }}>
        <Story />
      </div>
    ),
  ],
};

export default meta;
type Story = StoryObj<typeof FileTree>;

export const ActiveNodeHighlighted: Story = {
  args: {
    ir: mockCoverageData.ir,
    route: {
      ...DEFAULT_ROUTE_STATE,
      selectedFile: 'apps/web/src/components/CounterAndAction.tsx',
    },
    onUpdateRoute: () => {},
    onOpenQuickSearch: () => {},
  },
};

export const UntouchedOnly: Story = {
  args: {
    ir: mockCoverageData.ir,
    route: {
      ...DEFAULT_ROUTE_STATE,
      covFilter: 'untouched',
    },
    onUpdateRoute: () => {},
    onOpenQuickSearch: () => {},
  },
};

export const LowCoverageSorted: Story = {
  args: {
    ir: mockCoverageData.ir,
    route: {
      ...DEFAULT_ROUTE_STATE,
      covFilter: 'below80',
      sort: 'coverage-asc',
    },
    onUpdateRoute: () => {},
    onOpenQuickSearch: () => {},
  },
};
