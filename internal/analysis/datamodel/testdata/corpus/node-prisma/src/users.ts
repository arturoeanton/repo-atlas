import { PrismaClient } from '@prisma/client'

const prisma = new PrismaClient()

export async function listUsers() {
  return prisma.user.findMany({ include: { posts: true } })
}

export async function publish(authorId: number, title: string) {
  return prisma.post.create({ data: { title, authorId } })
}

export async function byEmail(email: string) {
  // tagged template: Prisma sends ${email} as a parameter
  return prisma.$queryRaw`SELECT id, email FROM users WHERE email = ${email}`
}

export async function byName(name: string) {
  return prisma.$queryRawUnsafe(`SELECT id FROM users WHERE name = '${name}'`)
}
