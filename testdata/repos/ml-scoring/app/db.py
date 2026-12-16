import os

from sqlalchemy import create_engine, text

engine = create_engine(os.environ["DATABASE_URL"])


def load_invoices(customer_id: str) -> list[dict]:
    with engine.connect() as conn:
        rows = conn.execute(text("SELECT total_cents, days_late FROM invoices WHERE customer_id = :c"), {"c": customer_id})
        return [dict(r._mapping) for r in rows]


def save_score(customer_id: str, score: float) -> None:
    with engine.begin() as conn:
        conn.execute(text("INSERT INTO scores (customer_id, score) VALUES (:c, :s)"), {"c": customer_id, "s": score})


def high_risk_customers(threshold: str) -> list[dict]:
    with engine.connect() as conn:
        rows = conn.execute(text(f"SELECT * FROM scores WHERE score > {threshold}"))
        return [dict(r._mapping) for r in rows]
