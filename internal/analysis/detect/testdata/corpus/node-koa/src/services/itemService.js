const db = require('../db');

async function listItems(limit = 20) {
  const { rows } = await db.query('SELECT * FROM items ORDER BY created_at DESC LIMIT $1', [limit]);
  return rows;
}

async function getItem(id) {
  const { rows } = await db.query('SELECT * FROM items WHERE id = $1', [id]);
  return rows[0];
}

async function createItem({ name, price }) {
  const { rows } = await db.query(
    'INSERT INTO items (name, price) VALUES ($1, $2) RETURNING *',
    [name, price],
  );
  await notifySlack(`new item ${name}`);
  return rows[0];
}

async function deleteItem(id) {
  await db.query('DELETE FROM items WHERE id = $1', [id]);
}

// Outbound HTTP client call, not an endpoint.
async function notifySlack(text) {
  await fetch('https://hooks.slack.com/services/T000/B000/XXXX', {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ text }),
  });
}

module.exports = { listItems, getItem, createItem, deleteItem };
