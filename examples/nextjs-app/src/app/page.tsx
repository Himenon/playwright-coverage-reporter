import { Suspense } from 'react';
import { CounterAndAction } from '../components/CounterAndAction';
import { DynamicRequestBanner } from '../components/DynamicRequestBanner';
import { getCachedCatalogSummary } from '../lib/cached-data';

export default async function HomePage() {
  const summary = await getCachedCatalogSummary();

  return (
    <main>
      <h1 id="cached-title">{summary.title}</h1>
      <p id="cached-count">Items: {summary.itemCount}</p>
      <Suspense fallback={<p>Loading SSR...</p>}>
        <DynamicRequestBanner />
      </Suspense>
      <CounterAndAction />
    </main>
  );
}
