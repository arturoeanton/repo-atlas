const pool = require('../db');

exports.listOrders = async (req, res) => {
  const { rows } = await pool.query('SELECT id, user_id, total FROM orders ORDER BY id DESC LIMIT 50');
  res.json(rows);
};

exports.getOrder = async (req, res) => {
  const { rows } = await pool.query('SELECT * FROM orders WHERE id = $1', [req.params.orderId]);
  if (rows.length === 0) return res.status(404).end();
  res.json(rows[0]);
};
