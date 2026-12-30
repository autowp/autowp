import {createServer} from 'node:http';

import {catalogueResponse} from './catalogue-api.mjs';

import {communityResponse} from './community-api.mjs';

const {reqHandler} = await import(new URL('../tmp/ui-build/server/server.mjs', import.meta.url));

const article = {
  id: '9007199254740993',
  authorId: '0',
  catname: 'test-drive',
  name: 'Road test',
  description: 'Road test of a prototype',
  html: '<p>The prototype drove 400 kilometres.</p>',
  createTime: null,
  previewUrl: '',
};

// Production SSR calls its gateway at localhost:8080. Both renderers see the same fixtures.
createServer(async (req, res) => {
  const url = new URL(req.url, 'http://localhost');
  if (url.pathname === '/health/ui') return res.writeHead(200).end();
  if (!url.pathname.startsWith('/api/')) {
    req.headers.host = 'en.wheelsage.org';
    return reqHandler(req, res);
  }
  res.setHeader('content-type', 'application/json');
  let body;
  if (req.method === 'POST') {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    try {
      body = JSON.parse(Buffer.concat(chunks).toString() || 'null');
    } catch {
      return res.writeHead(400).end(JSON.stringify({message: 'Invalid JSON'}));
    }
  }
  const fixture = catalogueResponse(req.method, url, body) ?? communityResponse(req.method, url, body);
  if (fixture !== undefined) return res.end(JSON.stringify(fixture));
  switch (req.method + ' ' + url.pathname) {
    case 'GET /api/v3/articles':
      if (url.searchParams.get('page') === '1' && url.searchParams.get('limit') === '10') {
        return res.end(JSON.stringify({items: [article], paginator: null}));
      }
      break;
    case 'GET /api/v3/articles/test-drive':
      return res.end(JSON.stringify(article));
    case 'GET /api/v3/comments':
      return res.end(JSON.stringify({items: [], paginator: null}));
    case 'POST /api/v3/feedback':
      return res.end('{}');
  }
  res.writeHead(404).end(JSON.stringify({code: 5, message: 'Fixture not found'}));
}).listen(8080, '127.0.0.1');
