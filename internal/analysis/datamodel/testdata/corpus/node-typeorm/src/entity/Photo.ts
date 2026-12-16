import { Column, Entity, ManyToOne, PrimaryGeneratedColumn } from 'typeorm'
import { User } from './User'

@Entity()
export class Photo {
  @PrimaryGeneratedColumn()
  id: number

  @Column({ length: 500 })
  url: string

  @Column('int', { default: 0 })
  views: number

  @ManyToOne(() => User, (user) => user.photos, { nullable: false })
  owner: User
}
