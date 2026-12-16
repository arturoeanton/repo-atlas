from app.score import risk_score


def test_empty_customer(monkeypatch):
    monkeypatch.setattr("app.score.load_invoices", lambda c: [])
    assert risk_score("c1") == 0.0
