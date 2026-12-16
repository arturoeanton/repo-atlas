import 'reflect-metadata'
import { DataSource } from 'typeorm'
import { User } from './entity/User'
import { Photo } from './entity/Photo'
import { Role } from './entity/Role'

export const AppDataSource = new DataSource({
  type: 'mysql',
  host: 'localhost',
  database: 'gallery',
  entities: [User, Photo, Role],
})
