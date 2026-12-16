from app.main import app


@app.get("/test-only")
def only_in_tests():
    return {}
