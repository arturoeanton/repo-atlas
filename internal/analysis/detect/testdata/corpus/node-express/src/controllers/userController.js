const userService = require('../services/userService');

async function listUsers(req, res, next) {
  try {
    res.json(await userService.listUsers());
  } catch (err) {
    next(err);
  }
}

async function getUser(req, res, next) {
  try {
    const user = await userService.getUser(req.params.id);
    if (!user) return res.status(404).end();
    res.json(user);
  } catch (err) {
    next(err);
  }
}

async function createUser(req, res, next) {
  try {
    const user = await userService.createUser(req.body);
    res.status(201).json(user);
  } catch (err) {
    next(err);
  }
}

async function updateUser(req, res, next) {
  try {
    res.json(await userService.updateUser(req.params.id, req.body));
  } catch (err) {
    next(err);
  }
}

async function removeUser(req, res, next) {
  try {
    await userService.removeUser(req.params.id);
    res.status(204).end();
  } catch (err) {
    next(err);
  }
}

module.exports = { listUsers, getUser, createUser, updateUser, removeUser };
