const itemService = require('../services/itemService');

async function listItems(ctx) {
  ctx.body = await itemService.listItems(ctx.query.limit);
}

async function createItem(ctx) {
  ctx.status = 201;
  ctx.body = await itemService.createItem(ctx.request.body);
}

async function deleteItem(ctx) {
  await itemService.deleteItem(ctx.params.id);
  ctx.status = 204;
}

module.exports = { listItems, createItem, deleteItem };
