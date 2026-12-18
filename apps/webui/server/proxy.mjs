import http from 'node:http';
import https from 'node:https';

export function reply(response, status, message) {
  response.writeHead(status, {
    'Content-Type': 'text/plain; charset=utf-8',
    'Cache-Control': 'no-store',
  });
  response.end(message);
}

function upstream(request, target, path, headers, websocket = false) {
  const forwarded = { ...request.headers };
  const nominated = String(forwarded.connection || '')
    .split(',')
    .map((name) => name.trim().toLowerCase());
  for (const name of [
    ...nominated,
    'authorization',
    'cookie',
    'x-api-key',
    'proxy-authorization',
    'forwarded',
    'origin',
    'connection',
    'upgrade',
    'keep-alive',
    'proxy-connection',
    'te',
    'trailer',
    'transfer-encoding',
  ])
    delete forwarded[name];
  for (const name of Object.keys(forwarded))
    if (name.startsWith('x-forwarded-')) delete forwarded[name];
  forwarded.host = target.host;
  if (websocket) {
    forwarded.connection = 'Upgrade';
    forwarded.upgrade = 'websocket';
  }
  return (target.protocol === 'https:' ? https : http).request({
    hostname: target.hostname,
    port: target.port,
    protocol: target.protocol,
    method: request.method,
    path,
    headers: { ...forwarded, ...headers },
  });
}

export function forwardHttp(request, response, target, path, headers) {
  const proxy = upstream(request, target, path, headers);
  proxy.setTimeout(300000, () => proxy.destroy(new Error('timeout')));
  proxy.on('response', (incoming) => {
    const clean = { ...incoming.headers };
    for (const name of [
      'set-cookie',
      'www-authenticate',
      'connection',
      'transfer-encoding',
      'access-control-allow-origin',
      'access-control-allow-credentials',
    ])
      delete clean[name];
    clean['cache-control'] = 'no-store';
    response.writeHead(incoming.statusCode, clean);
    incoming.pipe(response);
    incoming.on('error', () => response.destroy());
  });
  proxy.on('error', () => {
    if (!response.headersSent) reply(response, 502, 'Backend unavailable');
    else response.destroy();
  });
  request.on('aborted', () => proxy.destroy());
  response.on('close', () => {
    if (!response.writableFinished) proxy.destroy();
  });
  request.pipe(proxy);
}

export function rejectUpgrade(socket, status) {
  socket.end(`HTTP/1.1 ${status}\r\nConnection: close\r\nContent-Length: 0\r\n\r\n`);
}

export function forwardWebSocket(request, socket, head, target, path, headers) {
  const proxy = upstream(request, target, path, headers, true);
  proxy.setTimeout(10000, () => proxy.destroy());
  proxy.on('upgrade', (incoming, peer, initial) => {
    peer.setTimeout(0);
    const handshake = [
      'HTTP/1.1 101 Switching Protocols',
      'Upgrade: websocket',
      'Connection: Upgrade',
    ];
    for (const name of [
      'sec-websocket-accept',
      'sec-websocket-protocol',
      'sec-websocket-extensions',
    ]) {
      if (incoming.headers[name]) handshake.push(`${name}: ${incoming.headers[name]}`);
    }
    socket.write(handshake.join('\r\n') + '\r\n\r\n');
    if (initial.length) socket.write(initial);
    if (head.length) peer.write(head);
    socket.pipe(peer);
    peer.pipe(socket);
    socket.on('error', () => peer.destroy());
    peer.on('error', () => socket.destroy());
    socket.on('close', () => peer.destroy());
    peer.on('close', () => socket.destroy());
  });
  proxy.on('response', (incoming) => {
    incoming.resume();
    rejectUpgrade(socket, '502 Bad Gateway');
  });
  proxy.on('error', () => {
    if (!socket.destroyed) rejectUpgrade(socket, '502 Bad Gateway');
  });
  socket.on('error', () => proxy.destroy());
  socket.on('close', () => proxy.destroy());
  proxy.end();
}
