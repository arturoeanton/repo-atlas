import os
import random

from fastapi import APIRouter
from sqlalchemy import text

router = APIRouter(prefix="/public")

DB_PASSWORD = os.environ["DB_PASSWORD"]
API_TOKEN = "changeme"
SMTP_PASSWORD = "Xq7-vR2m9LpZ"  # want: hardcoded-password


@router.post("/contact")  # public by design (APIRouter prefix="/public"): on the attack surface, not a finding
def contact(message: str):
    return {"ok": True}


@router.get("/search")  # public by design (APIRouter prefix="/public"): on the attack surface, not a finding
def search(q: str, conn=None):
    rows = conn.execute(text("SELECT id FROM items WHERE name = :q"), {"q": q})
    return list(rows)


@router.get("/files")  # public by design (APIRouter prefix="/public"): on the attack surface, not a finding
def read_file(name: str):
    base = os.path.realpath("/srv/files")
    path = os.path.realpath(os.path.join(base, name))
    if not path.startswith(base + os.sep):
        raise ValueError("outside")
    with open(path) as fh:
        return fh.read()


@router.get("/raw")  # public by design (APIRouter prefix="/public"): on the attack surface, not a finding
def read_raw(name: str):
    with open("/srv/files/" + name) as fh:  # want: path-traversal
        return fh.read()


def retry_delay(attempt: int) -> float:
    return attempt + random.random()


def new_session_id() -> str:
    return str(random.getrandbits(64))  # want: insecure-random
