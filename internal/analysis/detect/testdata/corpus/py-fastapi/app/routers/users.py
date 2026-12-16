from fastapi import APIRouter

from app.cache import cache
from app.services import user_service

router = APIRouter(prefix="/users", tags=["users"])


@router.get("/me")
@cache(60)
async def read_me():
    return await user_service.current()


@router.get("/{user_id}")
async def get_user(user_id: int):
    return await user_service.get_user(user_id)


@router.post("/", status_code=201)
async def create_user(payload: dict):
    return await user_service.create_user(payload)
