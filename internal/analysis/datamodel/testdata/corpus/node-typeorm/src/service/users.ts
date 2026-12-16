import { AppDataSource } from '../data-source'
import { User } from '../entity/User'

const users = AppDataSource.getRepository(User)

export async function all() {
  return users.find({ relations: { photos: true } })
}

export async function save(u: User) {
  return users.save(u)
}

export async function searchByEmail(email: string) {
  return AppDataSource.query(`SELECT id, email FROM users WHERE email LIKE '%${email}%'`)
}
