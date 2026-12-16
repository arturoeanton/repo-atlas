const { sequelize, User, Project } = require('../models')

async function activeUsers() {
  return User.findAll({ where: { email: { [Op.ne]: null } } })
}

async function createProject(ownerId, title) {
  return Project.create({ ownerId, title })
}

async function findByEmail(email) {
  return sequelize.query("SELECT id FROM app_users WHERE email = '" + email + "'")
}

module.exports = { activeUsers, createProject, findByEmail }
