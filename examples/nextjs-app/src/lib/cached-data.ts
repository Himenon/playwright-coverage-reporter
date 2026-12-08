'use cache';

import { cacheLife } from 'next/cache';

export interface CatalogSummary {
  title: string;
  itemCount: number;
}

export async function getCachedCatalogSummary(): Promise<CatalogSummary> {
  cacheLife('minutes');
  return {
    title: 'Next.js 16 Cache Components Demo',
    itemCount: 3,
  };
}
