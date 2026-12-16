import { Injectable } from '@nestjs/common';
import { InjectRepository } from '@nestjs/typeorm';
import { Repository } from 'typeorm';
import { Cat } from './cat.entity';

@Injectable()
export class CatsService {
  constructor(@InjectRepository(Cat) private repo: Repository<Cat>) {}

  findAll(): Promise<Cat[]> {
    return this.repo.find();
  }

  findOne(id: number): Promise<Cat | null> {
    return this.repo.findOneBy({ id });
  }

  create(data: Partial<Cat>): Promise<Cat> {
    const cat = this.repo.create(data);
    return this.repo.save(cat);
  }
}
