const Router = require('@koa/router');
const itemsRouter = require('./items');

const api = new Router({ prefix: '/api' });

api.get('/ping', (ctx) => {
  ctx.body = 'pong';
});

api.use('/items', itemsRouter.routes(), itemsRouter.allowedMethods());

module.exports = api;
