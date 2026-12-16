from app.db import load_invoices, save_score


def risk_score(customer_id: str) -> float:
    invoices = load_invoices(customer_id)
    if not invoices:
        return 0.0
    late = 0
    for inv in invoices:
        if inv["days_late"] > 30 and inv["total_cents"] > 0:
            late += 2
        elif inv["days_late"] > 0:
            late += 1
    score = min(1.0, late / (len(invoices) * 2))
    save_score(customer_id, score)
    return score


def recalculate_all(customer_ids: list[str]) -> int:
    count = 0
    for cid in customer_ids:
        risk_score(cid)
        count += 1
    return count


def safe_score(customer_id: str) -> float:
    try:
        return risk_score(customer_id)
    except:
        pass
    return 0.0
