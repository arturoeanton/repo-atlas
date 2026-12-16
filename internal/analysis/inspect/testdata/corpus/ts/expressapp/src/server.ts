import express from 'express';
import { execFile, exec } from 'child_process';
import { requireAuth } from './auth';

const app = express();

app.get('/health', (req, res) => res.send('ok'));
app.post('/webhooks/stripe', (req, res) => res.sendStatus(204)); // want: unauthenticated-endpoint

app.use(requireAuth);

app.post('/convert', (req, res) => {
  execFile('convert', ['in.png', 'out.jpg'], () => res.sendStatus(204));
});

app.post('/ping', (req, res) => {
  exec(`ping -c 1 ${req.body.host}`, () => res.sendStatus(204)); // want: command-injection
});

app.get('/proxy', async (req, res) => {
  const r = await fetch(req.query.url as string); // want: ssrf
  res.send(await r.text());
});

app.get('/fail', (req, res) => {
  try {
    throw new Error('x');
  } catch (err: any) {
    res.status(500).json({ error: err.stack }); // want: error-detail-leak
  }
});

app.listen(3000);
