const { Model, DataTypes } = require('sequelize')

module.exports = (sequelize) => {
  class Project extends Model {}
  Project.init({
    title: { type: DataTypes.STRING, allowNull: false },
    budget: DataTypes.DECIMAL(10, 2),
  }, { sequelize, modelName: 'Project' })
  return Project
}
