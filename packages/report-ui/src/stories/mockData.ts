import type { CoverageReportData } from '../types';

export const mockCoverageData: CoverageReportData = {
  ir: {
    schemaVersion: 1,
    monorepoRoot: '/workspace',
    workspaceProjects: [
      { id: '@acme/web', name: '@acme/web', root: 'apps/web' },
      { id: '@acme/ui', name: '@acme/ui', root: 'packages/ui' },
      { id: '@acme/api', name: '@acme/api', root: 'apps/api' },
    ],
    playwrightProjects: ['Desktop Chrome', 'Mobile Chrome'],
    files: {
      'apps/web/src/app/page.tsx': {
        workspaceProject: '@acme/web',
        sourceHash: 'sha256:page1',
        lines: {
          '3': { 'Desktop Chrome': { ssr: 4 }, 'Mobile Chrome': { ssr: 2 } },
          '4': { 'Desktop Chrome': { ssr: 4 }, 'Mobile Chrome': { ssr: 2 } },
          '5': {},
          '7': { 'Desktop Chrome': { ssr: 4 }, 'Mobile Chrome': { ssr: 2 } },
        },
        functions: [
          {
            name: 'HomePage',
            startLine: 3,
            endLine: 8,
            counts: { 'Desktop Chrome': { ssr: 4 }, 'Mobile Chrome': { ssr: 2 } },
          },
        ],
        branches: [
          {
            id: 0,
            arm: 0,
            startLine: 4,
            endLine: 4,
            counts: { 'Desktop Chrome': { ssr: 4 } },
          },
          { id: 0, arm: 1, startLine: 5, endLine: 5, counts: {} },
        ],
      },
      'apps/web/src/components/CounterAndAction.tsx': {
        workspaceProject: '@acme/web',
        sourceHash: 'sha256:counter1',
        lines: {
          '4': { 'Desktop Chrome': { csr: 6, ssr: 2 }, 'Mobile Chrome': { csr: 3, ssr: 1 } },
          '5': { 'Desktop Chrome': { csr: 6, ssr: 2 }, 'Mobile Chrome': { csr: 3, ssr: 1 } },
          '6': { 'Desktop Chrome': { csr: 4 }, 'Mobile Chrome': { csr: 2 } },
          '7': {},
          '9': { 'Desktop Chrome': { csr: 6, ssr: 2 }, 'Mobile Chrome': { csr: 3, ssr: 1 } },
        },
        functions: [
          {
            name: 'CounterAndAction',
            startLine: 4,
            endLine: 10,
            counts: { 'Desktop Chrome': { csr: 6, ssr: 2 } },
          },
        ],
        branches: [
          { id: 0, arm: 0, startLine: 6, endLine: 6, counts: { 'Desktop Chrome': { csr: 4 } } },
          { id: 0, arm: 1, startLine: 7, endLine: 7, counts: {} },
        ],
      },
      'packages/ui/src/Button.tsx': {
        workspaceProject: '@acme/ui',
        sourceHash: 'sha256:btn1',
        lines: {
          '2': { 'Desktop Chrome': { csr: 12, ssr: 4 }, 'Mobile Chrome': { csr: 8, ssr: 2 } },
          '3': { 'Desktop Chrome': { csr: 12, ssr: 4 }, 'Mobile Chrome': { csr: 8, ssr: 2 } },
        },
        functions: [
          {
            name: 'Button',
            startLine: 2,
            endLine: 4,
            counts: { 'Desktop Chrome': { csr: 12, ssr: 4 } },
          },
        ],
        branches: [],
      },
      'packages/ui/src/UnusedModal.tsx': {
        workspaceProject: '@acme/ui',
        sourceHash: 'sha256:unused1',
        lines: {
          '1': {},
          '2': {},
          '3': {},
        },
        functions: [{ name: 'UnusedModal', startLine: 1, endLine: 4, counts: {} }],
        branches: [],
      },
      'apps/api/src/routes/health.ts': {
        workspaceProject: '@acme/api',
        sourceHash: 'sha256:health1',
        lines: {
          '1': { 'Desktop Chrome': { ssr: 2 } },
          '2': { 'Desktop Chrome': { ssr: 2 } },
        },
        functions: [
          {
            name: 'getHealth',
            startLine: 1,
            endLine: 3,
            counts: { 'Desktop Chrome': { ssr: 2 } },
          },
        ],
        branches: [],
      },
    },
  },
  sources: {
    'apps/web/src/app/page.tsx': [
      "import { redirect } from 'next/navigation';",
      '',
      'export default async function HomePage({ isAuthed }: { isAuthed?: boolean }) {',
      '  if (isAuthed) {',
      "    redirect('/dashboard');",
      '  }',
      '  return <main>Login</main>;',
      '}',
    ].join('\n'),
    'apps/web/src/components/CounterAndAction.tsx': [
      "'use client';",
      "import { useState } from 'react';",
      '',
      'export function CounterAndAction() {',
      '  const [count, setCount] = useState(0);',
      '  const label = count > 0 ? `Count: ${count}` : "Start";',
      '  if (count > 10) return <span>Limit reached</span>;',
      '',
      '  return <button onClick={() => setCount((c) => c + 1)}>{label}</button>;',
      '}',
    ].join('\n'),
    'packages/ui/src/Button.tsx': [
      'export interface ButtonProps { label: string }',
      'export function Button({ label }: ButtonProps) {',
      '  return <button type="button">{label}</button>;',
      '}',
    ].join('\n'),
    'packages/ui/src/UnusedModal.tsx': [
      'export function UnusedModal({ open }: { open: boolean }) {',
      '  if (!open) return null;',
      '  return <div role="dialog">Unused</div>;',
      '}',
    ].join('\n'),
    'apps/api/src/routes/health.ts': [
      'export function getHealth() {',
      "  return { status: 'ok' };",
      '}',
    ].join('\n'),
  },
};
