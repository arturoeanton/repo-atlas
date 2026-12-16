import hashlib
import subprocess

import yaml
from fastapi import APIRouter, Depends

from app.deps import get_current_user

router = APIRouter(prefix="/admin", dependencies=[Depends(get_current_user)])


@router.post("/backup")
def backup(target: str):
    subprocess.run(["pg_dump", "-f", target], check=True)
    return {"ok": True}


@router.post("/restore")
def restore(name: str):
    subprocess.run("pg_restore " + name, shell=True, check=True)  # want: command-injection
    return {"ok": True}


@router.post("/config")
def load_config(raw: str):
    cfg = yaml.safe_load(raw)
    legacy = yaml.load(raw)  # want: unsafe-deserialization
    return {"cfg": cfg, "legacy": legacy}


def etag_for(body: bytes) -> str:
    return hashlib.md5(body).hexdigest()


def hash_password(password: str) -> str:
    return hashlib.sha1(password.encode()).hexdigest()  # want: weak-hash


@router.delete("/items/{item_id}")
def delete_item(item_id: int, url: str):
    # SQLAlchemy session calls are not HTTP clients (real false positive: SSRF alto).
    item = db.session.get(Item, item_id)
    db.session.delete(item)
    db.session.commit()
    return {"ok": True}
