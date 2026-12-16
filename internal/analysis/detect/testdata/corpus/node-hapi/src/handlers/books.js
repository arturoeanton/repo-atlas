'use strict';

const bookService = require('../services/bookService');

async function getBook(request, h) {
  const book = await bookService.getBook(request.params.id);
  return book || h.response({ error: 'not found' }).code(404);
}

async function saveBook(request, h) {
  const book = await bookService.saveBook(request.payload);
  return h.response(book).code(request.method === 'post' ? 201 : 200);
}

async function listBooks(request, h) {
  return bookService.listBooks();
}

module.exports = { getBook, saveBook, listBooks };
