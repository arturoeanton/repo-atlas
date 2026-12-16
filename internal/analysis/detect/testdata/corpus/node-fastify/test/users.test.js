const { test } = require('node:test');
const assert = require('node:assert');
const build = require('../src/server');

test('GET /api/users/:id', async () => {
  const app = build();
  app.get('/__test__/reset', async () => ({ reset: true }));
  const res = await app.inject({ method: 'GET', url: '/api/users/1' });
  assert.strictEqual(res.statusCode, 200);
});
