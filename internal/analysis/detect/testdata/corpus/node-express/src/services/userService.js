const axios = require('axios');
const userRepository = require('../repositories/userRepository');

async function listUsers() {
  return userRepository.findAll();
}

async function getUser(id) {
  return userRepository.findById(id);
}

async function createUser(data) {
  return userRepository.insert(data);
}

async function updateUser(id, data) {
  return userRepository.update(id, data);
}

async function removeUser(id) {
  return userRepository.deleteById(id);
}

// Outbound HTTP client calls, not endpoints.
async function fetchGithubProfile(login) {
  const { data } = await axios.get(`https://api.github.com/users/${login}`);
  await fetch('https://hooks.example.com/profile-synced', { method: 'POST', body: JSON.stringify({ login }) });
  return data;
}

module.exports = { listUsers, getUser, createUser, updateUser, removeUser, fetchGithubProfile };
