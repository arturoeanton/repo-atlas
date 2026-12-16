const db = require('../db');

function findById(id) {
  return db('users').where({ id }).first();
}

async function upsert(user) {
  const [row] = await db('users').insert(user).onConflict('email').merge().returning('*');
  return row;
}

function deleteById(id) {
  return db('users').where({ id }).del();
}

module.exports = { findById, upsert, deleteById };
