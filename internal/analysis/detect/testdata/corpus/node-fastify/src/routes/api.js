const adminRoutes = require('./admin');

async function getStatus(request, reply) {
  return { version: process.env.APP_VERSION || 'dev' };
}

module.exports = async function apiRoutes(fastify, opts) {
  fastify.register(adminRoutes, { prefix: '/admin' });

  fastify.get('/status', getStatus);
};
