from sqlalchemy import insert, select

from app.db import SessionLocal
from app.models import User


def find_by_id(user_id):
    with SessionLocal() as session:
        return session.execute(select(User).where(User.id == user_id)).scalar_one_or_none()


def insert(payload):
    with SessionLocal() as session:
        session.execute(insert(User).values(**payload))
        session.commit()
