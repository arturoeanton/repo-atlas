'use strict';

const Wreck = require('@hapi/wreck');

const listAuthors = async (request, h) => {
  const { payload } = await Wreck.get('https://openlibrary.org/authors.json', { json: true });
  return payload;
};

const deleteAuthor = (request, h) => h.response().code(204);

module.exports = {
  name: 'authors',
  version: '1.0.0',
  register: async (server, options) => {
    server.route({ method: 'GET', path: '/authors', handler: listAuthors });
    server.route({ method: 'DELETE', path: '/authors/{authorId}', handler: deleteAuthor });
  },
};
