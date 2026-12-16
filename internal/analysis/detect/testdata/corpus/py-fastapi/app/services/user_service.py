from app.repositories import user_repository


async def current():
    return {"id": 0}


async def get_user(user_id):
    return user_repository.find_by_id(user_id)


async def create_user(payload):
    return user_repository.insert(payload)
