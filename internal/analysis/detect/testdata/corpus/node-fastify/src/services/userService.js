const { request } = require('undici');
const userRepo = require('../repositories/userRepo');

async function getUser(id) {
  return userRepo.findById(id);
}

async function saveUser(data) {
  return userRepo.upsert(data);
}

async function removeUser(id) {
  return userRepo.deleteById(id);
}

// Outbound HTTP call (client), not an endpoint.
async function verifyEmail(email) {
  const { body } = await request('https://api.mailcheck.example.com/v1/verify', {
    method: 'POST',
    body: JSON.stringify({ email }),
  });
  return body.json();
}

module.exports = { getUser, saveUser, removeUser, verifyEmail };
