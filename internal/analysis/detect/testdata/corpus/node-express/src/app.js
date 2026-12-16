const express = require('express');
const config = require('./config');
const { API_PREFIX } = require('./config');
const apiRouter = require('./routes');
const healthRouter = require('./routes/health');

const app = express();
app.use(express.json());

app.use('/api', apiRouter);
app.use(config.API_PREFIX + '/health', healthRouter);

app.get(`${API_PREFIX}/version`, (req, res) => res.json({ version: '1.4.0' }));
app.all('/ping', (req, res) => res.send('pong'));

// app.get('/debug/env', (req, res) => res.json(process.env));

if (require.main === module) {
  app.listen(config.PORT, () => console.log(`listening on ${config.PORT}`));
}

module.exports = app;
