import { Body, Controller, Get, HttpCode, Param, ParseIntPipe, Post, UseGuards } from '@nestjs/common';
import { AuthGuard } from '../auth/auth.guard';
import { CatsService } from './cats.service';
import { Cat } from './cat.entity';

@Controller({ path: 'cats', version: '1' })
export class CatsController {
  constructor(private readonly catsService: CatsService) {}

  @Get()
  findAll(): Promise<Cat[]> {
    return this.catsService.findAll();
  }

  @Get(':id')
  findOne(@Param('id', ParseIntPipe) id: number): Promise<Cat | null> {
    return this.catsService.findOne(id);
  }

  @Post()
  @UseGuards(AuthGuard)
  @HttpCode(201)
  create(@Body() body: Partial<Cat>): Promise<Cat> {
    return this.catsService.create(body);
  }

  // @Delete(':id')
  // remove(@Param('id') id: string) { return this.catsService.remove(+id); }
}
