import { Body, Controller, Delete, Get, Param, Put, Version } from '@nestjs/common';
import { DogsService, Dog } from './dogs.service';

@Controller('dogs')
export class DogsController {
  constructor(private readonly dogsService: DogsService) {}

  @Version('2')
  @Get()
  findAll(): Dog[] {
    return this.dogsService.findAll();
  }

  @Put(':id')
  update(@Param('id') id: string, @Body() body: Partial<Dog>): Dog {
    return this.dogsService.update(id, body);
  }

  @Version(['1', '2'])
  @Delete(':id')
  remove(@Param('id') id: string): void {
    this.dogsService.remove(id);
  }
}
