const userService = require('../services/userService');

async function getUser(request, reply) {
  const user = await userService.getUser(request.params.id);
  if (!user) return reply.code(404).send({ error: 'not found' });
  return user;
}

async function create(request, reply) {
  const user = await userService.saveUser(request.body);
  reply.code(request.method === 'POST' ? 201 : 200);
  return user;
}

async function deleteUser(request, reply) {
  await userService.removeUser(request.params.id);
  reply.code(204).send();
}

module.exports = { getUser, create, deleteUser };
