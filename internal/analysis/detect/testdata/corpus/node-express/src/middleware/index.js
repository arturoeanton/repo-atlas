const jwt = require('jsonwebtoken');

function auth(req, res, next) {
  const token = (req.headers.authorization || '').replace('Bearer ', '');
  try {
    req.user = jwt.verify(token, process.env.JWT_SECRET);
    next();
  } catch (err) {
    res.status(401).json({ error: 'unauthorized' });
  }
}

function validate(schema) {
  return (req, res, next) => {
    const { error } = schema.validate({ ...req.params, ...req.body });
    if (error) return res.status(400).json({ error: error.message });
    next();
  };
}

module.exports = { auth, validate };
