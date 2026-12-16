const { Router } = require('express');
const { listOrders, getOrder } = require('../controllers/orderController');
const { auth } = require('../middleware');

const ordersRouter = Router();

ordersRouter.get('/', listOrders);
ordersRouter.get('/:orderId', auth, getOrder);
// ordersRouter.post('/', createOrder); // TODO: enable once payments land

module.exports = { ordersRouter };
