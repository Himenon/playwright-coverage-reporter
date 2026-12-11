import type { Meta, StoryObj } from '@storybook/react-vite';
import { QuickOpenModal } from '../components/QuickOpenModal';
import { DEFAULT_ROUTE_STATE } from '../router';
import { mockCoverageData } from './mockData';

const meta: Meta<typeof QuickOpenModal> = {
  title: 'Components/QuickOpenModal',
  component: QuickOpenModal,
};

export default meta;
type Story = StoryObj<typeof QuickOpenModal>;

export const Open: Story = {
  args: {
    open: true,
    ir: mockCoverageData.ir,
    route: DEFAULT_ROUTE_STATE,
    onSelectFile: () => {},
    onClose: () => {},
  },
};
