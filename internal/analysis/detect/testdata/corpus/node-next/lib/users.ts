import { prisma } from './db';

export async function getUserById(id: number) {
  return prisma.user.findUnique({ where: { id } });
}

export async function deleteUser(id: number) {
  await prisma.user.delete({ where: { id } });
}
