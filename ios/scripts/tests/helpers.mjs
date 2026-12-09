import { generateKeyPairSync } from 'node:crypto';
import { createServer } from 'node:http';
import { AscClient } from '../asc-client.mjs';

export function testKeyPair() {
  const { privateKey, publicKey } = generateKeyPairSync('ec', { namedCurve: 'P-256' });
  return {
    privateKeyP8: privateKey.export({ type: 'pkcs8', format: 'pem' }),
    publicKey,
  };
}

export function testClient(baseUrl) {
  const { privateKeyP8 } = testKeyPair();
  return new AscClient({ keyId: 'TESTKEY123', privateKeyP8, baseUrl });
}

export async function startMockServer(handler) {
  const requests = [];
  const serverErrors = [];
  const server = createServer(async (request, response) => {
    const chunks = [];
    for await (const chunk of request) chunks.push(chunk);
    const record = {
      method: request.method,
      url: request.url,
      headers: request.headers,
      body: Buffer.concat(chunks),
    };
    record.json = () => JSON.parse(record.body.toString('utf8'));
    requests.push(record);
    try {
      await handler(record, response);
    } catch (error) {
      serverErrors.push(error);
      if (!response.headersSent) {
        response.writeHead(500, { 'Content-Type': 'application/json' });
      }
      response.end(JSON.stringify({ errors: [{ detail: error.message }] }));
    }
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const address = server.address();
  return {
    baseUrl: `http://127.0.0.1:${address.port}`,
    requests,
    serverErrors,
    close: () => new Promise((resolve, reject) => {
      server.close((error) => error ? reject(error) : resolve());
    }),
  };
}

export function sendJson(response, status, payload) {
  response.writeHead(status, { 'Content-Type': 'application/json' });
  response.end(JSON.stringify(payload));
}
