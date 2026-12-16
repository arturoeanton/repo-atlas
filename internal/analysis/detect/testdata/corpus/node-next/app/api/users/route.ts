import { NextRequest, NextResponse } from 'next/server';
import { prisma } from '@/lib/db';

export async function GET(req: NextRequest) {
  const users = await prisma.user.findMany({ take: 50 });
  return NextResponse.json(users);
}

export async function POST(req: NextRequest) {
  const body = await req.json();
  const user = await prisma.user.create({ data: { name: body.name, email: body.email } });
  return NextResponse.json(user, { status: 201 });
}
