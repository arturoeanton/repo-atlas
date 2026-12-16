const Koa = require('koa');
const Router = require('@koa/router');
const bodyParser = require('koa-bodyparser');
const api = require('./routes/api');

const app = new Koa();
const pub = new Router();

pub.get('/', (ctx) => {
  ctx.body = { name: 'koa-items' };
});

app.use(bodyParser());
app.use(pub.routes());
app.use(api.routes()).use(api.allowedMethods());

app.listen(process.env.PORT || 3000);
