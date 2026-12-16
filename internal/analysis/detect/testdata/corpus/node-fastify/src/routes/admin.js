const { deleteUser } = require('../handlers/users');
const db = require('../db');

async function getStats(request, reply) {
  const [{ count }] = await db('users').count('id as count');
  return { users: Number(count) };
}

async function adminRoutes(fastify) {
  fastify.addHook('onRequest', async (request, reply) => {
    if (request.headers['x-admin-token'] !== process.env.ADMIN_TOKEN) {
      reply.code(403).send({ error: 'forbidden' });
    }
  });

  fastify.get('/stats', getStats);
  fastify.delete('/users/:id', deleteUser);
  // fastify.post('/users/:id/impersonate', impersonate);
}

module.exports = adminRoutes;
