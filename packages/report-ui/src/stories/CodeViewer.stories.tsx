import type { Meta, StoryObj } from '@storybook/react-vite';
import { CodeViewer } from '../components/CodeViewer';
import { DEFAULT_ROUTE_STATE } from '../router';
import { mockCoverageData } from './mockData';

const meta: Meta<typeof CodeViewer> = {
  title: 'Components/CodeViewer',
  component: CodeViewer,
  decorators: [
    (Story) => (
      <div style={{ padding: '20px' }}>
        <Story />
      </div>
    ),
  ],
};

export default meta;
type Story = StoryObj<typeof CodeViewer>;

const filePath = 'apps/web/src/components/CounterAndAction.tsx';

export const WithSelectedLine: Story = {
  args: {
    filePath,
    fileCoverage: mockCoverageData.ir.files?.[filePath] ?? {},
    sourceCode: mockCoverageData.sources?.[filePath] ?? '',
    route: {
      ...DEFAULT_ROUTE_STATE,
      selectedFile: filePath,
      line: 7,
    },
  },
};
