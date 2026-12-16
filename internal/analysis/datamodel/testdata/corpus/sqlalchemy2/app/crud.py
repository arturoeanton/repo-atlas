from sqlalchemy import select, text
from sqlalchemy.orm import Session

from .models import Post, User


def get_user(session: Session, email: str):
    return session.execute(select(User).where(User.email == email)).scalar_one_or_none()


def wipe_posts(session: Session):
    session.execute(text("DELETE FROM posts"))


def count_tags(session: Session, prefix: str):
    return session.execute(text("SELECT count(*) FROM tags WHERE name LIKE :p"), {"p": prefix + "%"}).scalar()
