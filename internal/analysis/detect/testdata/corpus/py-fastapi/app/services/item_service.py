from app.repositories import item_repository


def list_items():
    return item_repository.all_items()


def featured():
    return item_repository.all_items()[:3]
