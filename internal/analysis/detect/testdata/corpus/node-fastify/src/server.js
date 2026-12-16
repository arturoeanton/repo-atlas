const Fastify = require('fastify');
const userRoutes = require('./routes/users');
const apiRoutes = require('./routes/api');

function build() {
  const fastify = Fastify({ logger: true });

  fastify.register(userRoutes, { prefix: '/api/users' });
  fastify.register(apiRoutes, { prefix: '/api' });

  fastify.get('/health', async () => ({ status: 'ok' }));

  return fastify;
}

if (require.main === module) {
  build().listen({ port: 3000, host: '0.0.0.0' });
}

module.exports = build;
