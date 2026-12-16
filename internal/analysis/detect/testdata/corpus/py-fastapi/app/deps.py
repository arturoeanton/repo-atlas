from fastapi import Header, HTTPException


def auth(authorization: str = Header(None)):
    if not authorization:
        raise HTTPException(status_code=401)
