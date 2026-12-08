import { NextResponse } from 'next/server';

export async function GET() {
  return NextResponse.json({ ok: true, runtime: 'nextjs-16-route-handler' });
}
