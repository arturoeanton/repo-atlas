'use strict';

const { getBook, saveBook, listBooks } = require('../handlers/books');

module.exports = [
  { method: 'GET', path: '/books/{id}', handler: getBook },
  { method: ['POST', 'PUT'], path: '/books', handler: saveBook },
  { method: 'GET', path: '/books', options: { auth: false, handler: listBooks } },
  // { method: 'DELETE', path: '/books/{id}', handler: deleteBook },
];
