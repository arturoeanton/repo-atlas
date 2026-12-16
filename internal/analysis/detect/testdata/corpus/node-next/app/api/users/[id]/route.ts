import { NextRequest, NextResponse } from 'next/server';
import { deleteUser, getUserById } from '@/lib/users';

export async function GET(req: NextRequest, { params }: { params: { id: string } }) {
  const user = await getUserById(Number(params.id));
  if (!user) return NextResponse.json({ error: 'not found' }, { status: 404 });
  return NextResponse.json(user);
}

export async function DELETE(req: NextRequest, { params }: { params: { id: string } }) {
  await deleteUser(Number(params.id));
  return new NextResponse(null, { status: 204 });
}
