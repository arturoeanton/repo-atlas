const Redis = require('ioredis')
const User = require('../models/User')

const redis = new Redis(process.env.REDIS_URL)

async function login(user, sessionId) {
  await redis.set(`session:${sessionId}`, JSON.stringify({ id: user.id }))
  await redis.set(`cache:user:${user.id}`, JSON.stringify(user), 'EX', 300)
}

async function cachedUser(id) {
  const hit = await redis.get(`cache:user:${id}`)
  if (hit) return JSON.parse(hit)
  return User.findById(id)
}

async function purge() {
  return User.deleteMany({})
}

module.exports = { login, cachedUser, purge }
