import http from 'node:http';
import { createUnifiedApi } from './unified.mjs';
import { createReadStream } from 'node:fs';
import { realpath, stat } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { resolve, relative, extname, isAbsolute } from 'node:path';
import { timingSafeEqual } from 'node:crypto';
import { acceptedEncodings } from './static-encoding.mjs';
import { rejectUpgrade, reply } from './proxy.mjs';

const env = process.env;
const host = env.ICARUS_WEBUI_HOST || '127.0.0.1';
const port = Number(env.ICARUS_WEBUI_PORT || 8080);
const user = env.ICARUS_WEBUI_USER || '';
const password = env.ICARUS_WEBUI_PASSWORD || '';
if (Boolean(user) !== Boolean(password) || user.includes(':'))
  throw new Error('Set a valid WEBUI user and password together.');
if (!['127.0.0.1', '::1', 'localhost'].includes(host) && !password)
  throw new Error('Non-loopback listening requires ICARUS_WEBUI_USER and ICARUS_WEBUI_PASSWORD.');
const origin = new URL(
  env.ICARUS_WEBUI_ORIGIN || `http://${host.includes(':') ? `[${host}]` : host}:${port}`,
).origin;
const root = await realpath(fileURLToPath(new URL('../apps/shell/dist/', import.meta.url)));
const unifiedApi = createUnifiedApi(env, origin);
const mime = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
};
const matches = (path, prefix) =>
  path === prefix || path.startsWith(prefix + '/') || path.startsWith(prefix + '?');
function authorized(request) {
  if (!password) return true;
  const expected = Buffer.from('Basic ' + Buffer.from(`${user}:${password}`).toString('base64'));
  const actual = Buffer.from(request.headers.authorization || '');
  return actual.length === expected.length && timingSafeEqual(actual, expected);
}
function allowed(request, websocket = false) {
  if (request.headers.host !== new URL(origin).host) return false;
  if (request.headers['sec-fetch-site'] === 'cross-site') return false;
  if (!websocket && ['GET', 'HEAD'].includes(request.method)) return true;
  return request.headers.origin === origin;
}
const server = http.createServer(async (request, response) => {
  response.setHeader('X-Content-Type-Options', 'nosniff');
  response.setHeader('Referrer-Policy', 'same-origin');
  response.setHeader('X-Frame-Options', 'DENY');
  if (request.url === '/health' && request.method === 'GET') return reply(response, 200, 'ok');
  if (!authorized(request)) {
    response.setHeader('WWW-Authenticate', 'Basic realm="Icarus", charset="UTF-8"');
    return reply(response, 401, 'Authentication required');
  }
  if (!allowed(request)) return reply(response, 403, 'Origin rejected');
  if (matches(request.url, '/api/unified')) return unifiedApi(request, response);
  if (!['GET', 'HEAD'].includes(request.method)) return reply(response, 405, 'Method not allowed');
  try {
    const path = decodeURIComponent(new URL(request.url, origin).pathname);
    if (path.includes('\\') || path.includes('\0')) return reply(response, 400, 'Invalid path');
    const file = await realpath(resolve(root, '.' + (path === '/' ? '/index.html' : path)));
    const child = relative(root, file);
    if (child.startsWith('..') || isAbsolute(child) || !(await stat(file)).isFile())
      return reply(response, 404, 'Not found');
    let representation = file;
    let encoding;
    for (const candidate of acceptedEncodings(request.headers['accept-encoding'])) {
      if (candidate === 'identity') {
        encoding = 'identity';
        break;
      }
      try {
        const compressed = await realpath(file + (candidate === 'br' ? '.br' : '.gz'));
        const compressedChild = relative(root, compressed);
        if (
          compressedChild.startsWith('..') ||
          isAbsolute(compressedChild) ||
          !(await stat(compressed)).isFile()
        )
          continue;
        representation = compressed;
        encoding = candidate;
        break;
      } catch {
        /* An uncompressed build remains usable. */
      }
    }
    if (!encoding) return reply(response, 406, 'No acceptable representation');
    response.writeHead(200, {
      'Content-Type': mime[extname(file)] || 'application/octet-stream',
      Vary: 'Accept-Encoding',
      ...(encoding !== 'identity' ? { 'Content-Encoding': encoding } : {}),
      'Content-Length': (await stat(representation)).size,
      'Cache-Control': path.startsWith('/assets/')
        ? 'public, max-age=31536000, immutable'
        : 'no-cache',
    });
    if (request.method === 'HEAD') response.end();
    else {
      const stream = createReadStream(representation);
      stream.on('error', () => response.destroy());
      stream.pipe(response);
    }
  } catch {
    reply(response, 404, 'Not found');
  }
});
server.on('upgrade', (request, socket, head) => {
  if (!authorized(request)) return rejectUpgrade(socket, '401 Unauthorized');
  if (!allowed(request, true)) return rejectUpgrade(socket, '403 Forbidden');
  if (!unifiedApi.upgrade(request, socket, head)) rejectUpgrade(socket, '404 Not Found');
});
server.listen(port, host, () => console.log(`Icarus WebUI listening on ${host}:${port}`));
const connections = new Set();
server.on('connection', (socket) => {
  connections.add(socket);
  socket.on('close', () => connections.delete(socket));
});
for (const signal of ['SIGINT', 'SIGTERM'])
  process.on(signal, () => {
    server.close();
    server.closeAllConnections();
    for (const socket of connections) socket.destroy();
  });
