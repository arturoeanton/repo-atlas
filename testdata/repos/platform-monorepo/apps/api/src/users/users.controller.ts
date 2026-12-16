import { Controller, Get, Param, Post } from "@nestjs/common";
import { verifyToken } from "@acme/auth";

@Controller("users")
export class UsersController {
  @Get(":id")
  findOne(@Param("id") id: string) {
    return { id };
  }

  @Post()
  create() {
    return verifyToken("x");
  }
}
