from sqlalchemy import create_engine
from sqlalchemy.orm import sessionmaker

engine = create_engine("postgresql://shop@db/shop")
SessionLocal = sessionmaker(bind=engine)
