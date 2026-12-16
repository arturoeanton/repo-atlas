const mongoose = require('mongoose')
const { Schema } = mongoose

const userSchema = new Schema({
  email: { type: String, required: true, unique: true },
  name: String,
  org: { type: Schema.Types.ObjectId, ref: 'Org', required: true },
  createdAt: { type: Date, default: Date.now },
})

module.exports = mongoose.model('User', userSchema)
