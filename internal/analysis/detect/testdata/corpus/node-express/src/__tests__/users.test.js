const request = require('supertest');
const app = require('../app');

app.get('/test-only', (req, res) => res.send('only in tests'));

describe('users api', () => {
  it('returns a user', async () => {
    const res = await request(app).get('/api/users/1').set('Authorization', 'Bearer test');
    expect(res.status).toBe(200);
  });

  it('serves the test-only route', async () => {
    await request(app).get('/test-only').expect(200);
  });
});
