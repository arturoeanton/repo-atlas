import { Injectable, NotFoundException } from '@nestjs/common';

export interface Dog {
  id: string;
  name: string;
}

@Injectable()
export class DogsService {
  private readonly dogs = new Map<string, Dog>();

  findAll(): Dog[] {
    return [...this.dogs.values()];
  }

  update(id: string, patch: Partial<Dog>): Dog {
    const dog = this.dogs.get(id);
    if (!dog) throw new NotFoundException();
    const next = { ...dog, ...patch, id };
    this.dogs.set(id, next);
    return next;
  }

  remove(id: string): void {
    this.dogs.delete(id);
  }
}
