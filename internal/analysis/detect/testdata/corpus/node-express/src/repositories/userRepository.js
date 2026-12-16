const pool = require('../db');

async function findAll() {
  const { rows } = await pool.query('SELECT id, name, email FROM users ORDER BY id');
  return rows;
}

async function findById(id) {
  const { rows } = await pool.query('SELECT id, name, email FROM users WHERE id = $1', [id]);
  return rows[0];
}

async function insert({ name, email }) {
  const { rows } = await pool.query(
    'INSERT INTO users (name, email) VALUES ($1, $2) RETURNING *',
    [name, email],
  );
  return rows[0];
}

async function update(id, { name, email }) {
  const { rows } = await pool.query(
    'UPDATE users SET name = $2, email = $3 WHERE id = $1 RETURNING *',
    [id, name, email],
  );
  return rows[0];
}

async function deleteById(id) {
  await pool.query('DELETE FROM users WHERE id = $1', [id]);
}

module.exports = { findAll, findById, insert, update, deleteById };
