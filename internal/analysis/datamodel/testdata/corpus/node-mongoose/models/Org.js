const mongoose = require('mongoose')

const orgSchema = new mongoose.Schema({
  name: { type: String, required: true, unique: true },
  plan: String,
})

module.exports = mongoose.model('Org', orgSchema)
