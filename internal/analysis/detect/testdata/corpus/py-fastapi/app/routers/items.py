import httpx
from fastapi import APIRouter

from app.services import item_service

router = APIRouter()


@router.get("/")
def list_items():
    return item_service.list_items()


@router.get("/featured")
@router.get("/top")
def featured():
    return item_service.featured()


def fetch_prices():
    return httpx.get("https://prices.example.com/api/latest").json()
