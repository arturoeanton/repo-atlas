const { DataTypes } = require('sequelize')

module.exports = (sequelize) =>
  sequelize.define('Group', {
    name: { type: DataTypes.STRING, unique: true },
  }, { timestamps: false })
