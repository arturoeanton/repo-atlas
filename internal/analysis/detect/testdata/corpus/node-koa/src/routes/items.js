const Router = require('@koa/router');
const { listItems, createItem, deleteItem } = require('../controllers/items');
const itemService = require('../services/itemService');

const router = new Router();

router.get('/', listItems);
router.get('/:id', async (ctx) => {
  const item = await itemService.getItem(ctx.params.id);
  ctx.assert(item, 404, 'item not found');
  ctx.body = item;
});
router.post('/', createItem);
router.del('/:id', deleteItem);
// router.patch('/:id', patchItem);

module.exports = router;
