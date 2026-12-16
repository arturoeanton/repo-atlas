'use strict';

const Hapi = require('@hapi/hapi');
const bookRoutes = require('./routes/books');
const authorsPlugin = require('./plugins/authors');

const init = async () => {
  const server = Hapi.server({ port: process.env.PORT || 3000, host: '0.0.0.0' });

  server.route(bookRoutes);

  server.route({
    method: '*',
    path: '/{any*}',
    handler: (request, h) => h.response({ error: 'not found' }).code(404),
  });

  await server.register(authorsPlugin, { routes: { prefix: '/v1' } });

  await server.start();
  console.log('Server running on %s', server.info.uri);
};

init();
