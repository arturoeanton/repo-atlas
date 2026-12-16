from sqlalchemy import text

from app.db import SessionLocal


def all_items():
    with SessionLocal() as session:
        return session.execute(text("SELECT id, name FROM items")).all()
