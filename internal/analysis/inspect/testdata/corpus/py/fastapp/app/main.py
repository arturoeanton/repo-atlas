from fastapi import FastAPI

from app import admin, public

app = FastAPI()
app.include_router(public.router)
app.include_router(admin.router)


@app.get("/healthz")
def healthz():
    return {"ok": True}
