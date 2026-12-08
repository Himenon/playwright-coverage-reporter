import { headers } from 'next/headers';

export async function DynamicRequestBanner() {
  const hdrs = await headers();
  const ua = hdrs.get('user-agent') ?? '';
  const device = /Mobile|Android|Pixel/i.test(ua) ? 'mobile' : 'desktop';
  return <p id="ssr-device">SSR Device: {device}</p>;
}
