const { DataTypes } = require('sequelize')

module.exports = (sequelize) => {
  const User = sequelize.define('User', {
    id: { type: DataTypes.INTEGER, primaryKey: true, autoIncrement: true },
    email: { type: DataTypes.STRING, allowNull: false, unique: true },
    firstName: DataTypes.STRING,
    lastName: { type: DataTypes.STRING },
  }, {
    tableName: 'app_users',
  })
  return User
}
