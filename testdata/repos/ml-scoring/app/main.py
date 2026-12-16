from apscheduler.schedulers.background import BackgroundScheduler
from fastapi import FastAPI

from app.score import recalculate_all, risk_score

app = FastAPI(title="ml-scoring")
scheduler = BackgroundScheduler()


@app.post("/score")
def score(customer_id: str):
    return {"customer_id": customer_id, "score": risk_score(customer_id)}


@app.get("/portfolio/{customer_id}")
def portfolio(customer_id: str):
    value = risk_score(customer_id)
    return {"customer_id": customer_id, "risk": value, "segment": "alto" if value > 0.5 else "normal"}


def nightly_recalculation():
    recalculate_all([])


scheduler.add_job(nightly_recalculation, "cron", hour=2)
scheduler.start()


import yaml  # noqa: E402  (umbrales del modelo)


@app.post("/models/reload")
def reload_model(path: str):
    with open(path) as fh:
        thresholds = yaml.load(fh)
    return {"reloaded": len(thresholds)}
