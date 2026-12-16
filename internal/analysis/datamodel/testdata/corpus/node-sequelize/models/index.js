const { Sequelize } = require('sequelize')

const sequelize = new Sequelize(process.env.DATABASE_URL, { dialect: 'postgres' })

const User = require('./user')(sequelize)
const Project = require('./project')(sequelize)
const Group = require('./group')(sequelize)

User.hasMany(Project, { foreignKey: 'ownerId' })
Project.belongsTo(User, { as: 'owner', foreignKey: 'ownerId' })
User.belongsToMany(Group, { through: 'UserGroups' })
Group.belongsToMany(User, { through: 'UserGroups' })

module.exports = { sequelize, User, Project, Group }
