const { getUser, create } = require('../handlers/users');

const schema = {
  params: {
    type: 'object',
    properties: { id: { type: 'integer' } },
    required: ['id'],
  },
};

async function userRoutes(fastify, opts) {
  fastify.get('/:id', { schema }, getUser);

  fastify.route({
    method: ['POST', 'PUT'],
    url: '/',
    handler: create,
  });
}

module.exports = userRoutes;
