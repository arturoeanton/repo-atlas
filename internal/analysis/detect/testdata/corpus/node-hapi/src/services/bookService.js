'use strict';

const { Book } = require('../models/book');

async function getBook(id) {
  return Book.findByPk(id);
}

async function saveBook(data) {
  const [book] = await Book.upsert(data);
  return book;
}

async function listBooks() {
  return Book.findAll({ order: [['title', 'ASC']] });
}

module.exports = { getBook, saveBook, listBooks };
