import psycopg2

conn = psycopg2.connect("dbname=shop")


def get_order(order_id):
    cur = conn.cursor()
    cur.execute("SELECT id, total FROM orders WHERE id = %s", (order_id,))
    return cur.fetchone()


def list_orders():
    cur = conn.cursor()
    cur.execute("SELECT id, total FROM orders")
    return cur.fetchall()
