import { NextResponse } from 'next/server';
import { prisma } from '@/lib/db';

export const dynamic = 'force-dynamic';

export async function GET() {
  const [users, orders] = await Promise.all([prisma.user.count(), prisma.order.count()]);
  return NextResponse.json({ users, orders });
}
