const express = require('express');
const Joi = require('joi');
const controller = require('../controllers/userController');
const { auth, validate } = require('../middleware');

const ctrl = controller;
const router = express.Router();

const idSchema = Joi.object({ id: Joi.number().integer().required() });
const userSchema = Joi.object({ name: Joi.string().required(), email: Joi.string().email() });

router.get('/', controller.listUsers);
router.get('/:id', auth, validate(idSchema), controller.getUser);
router.post('/', auth, validate(userSchema), controller.createUser);
router.route('/:id').put(ctrl.updateUser).delete(ctrl.removeUser);

module.exports = router;
