import { Module } from '@nestjs/common';
import { TypeOrmModule } from '@nestjs/typeorm';
import { CatsModule } from './cats/cats.module';
import { DogsController } from './dogs/dogs.controller';
import { DogsService } from './dogs/dogs.service';
import { HealthController } from './health/health.controller';
import { Cat } from './cats/cat.entity';

@Module({
  imports: [
    TypeOrmModule.forRoot({
      type: 'postgres',
      url: process.env.DATABASE_URL,
      entities: [Cat],
      synchronize: false,
    }),
    CatsModule,
  ],
  controllers: [DogsController, HealthController],
  providers: [DogsService],
})
export class AppModule {}
