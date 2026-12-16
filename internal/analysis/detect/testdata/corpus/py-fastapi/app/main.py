from fastapi import Depends, FastAPI

from app.deps import auth
from app.routers import items, users

app = FastAPI(title="shop")
app.include_router(users.router, prefix="/api/v1")
app.include_router(items.router, prefix="/api/v1/items", dependencies=[Depends(auth)])


@app.get("/health")
def health():
    return {"ok": True}
