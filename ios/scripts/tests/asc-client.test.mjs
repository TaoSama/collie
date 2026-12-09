import assert from 'node:assert/strict';
import { createHash, verify } from 'node:crypto';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { createJwt, nextBuildNumber, uploadIpa } from '../asc-client.mjs';
import { sendJson, startMockServer, testClient, testKeyPair } from './helpers.mjs';

function decodeSegment(segment) {
  return JSON.parse(Buffer.from(segment, 'base64url').toString('utf8'));
}

test('team and individual JWTs have the required claims and valid ES256 signatures', () => {
  const { privateKeyP8, publicKey } = testKeyPair();
  for (const mode of ['team', 'individual']) {
    const token = createJwt({
      keyId: 'KEY123',
      privateKeyP8,
      issuerId: mode === 'team' ? 'issuer-123' : '',
      nowSeconds: 1700000000,
    });
    const [header, payload, signature] = token.split('.');
    assert.deepEqual(decodeSegment(header), { alg: 'ES256', kid: 'KEY123', typ: 'JWT' });
    const claims = decodeSegment(payload);
    assert.equal(claims.iat, 1700000000);
    assert.equal(claims.exp, 1700000600);
    assert.equal(claims.aud, 'appstoreconnect-v1');
    if (mode === 'team') {
      assert.equal(claims.iss, 'issuer-123');
      assert.equal('sub' in claims, false);
    } else {
      assert.equal(claims.sub, 'user');
      assert.equal('iss' in claims, false);
    }
    assert.equal(verify('sha256', Buffer.from(`${header}.${payload}`), {
      key: publicKey,
      dsaEncoding: 'ieee-p1363',
    }, Buffer.from(signature, 'base64url')), true);
  }
  assert.throws(() => createJwt({ keyId: 'K', privateKeyP8, lifetimeSeconds: 1201 }), /1200/);
});

test('next build scans paginated builds and all upload states, with build 2 as floor', async (t) => {
  const server = await startMockServer((request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (url.pathname === '/v1/apps') {
      return sendJson(response, 200, { data: [{ type: 'apps', id: 'app-1', attributes: { bundleId: 'example.app' } }] });
    }
    if (url.pathname === '/v1/builds') {
      if (url.searchParams.get('cursor') === 'second') {
        return sendJson(response, 200, { data: [{ id: 'b2', attributes: { version: '8' } }] });
      }
      return sendJson(response, 200, {
        data: [
          { id: 'b0', attributes: { version: 'not-numeric' } },
          { id: 'b1', attributes: { version: '7' } },
        ],
        links: { next: `${server.baseUrl}/v1/builds?cursor=second` },
      });
    }
    if (url.pathname === '/v1/apps/app-1/buildUploads') {
      if (url.searchParams.get('cursor') === 'second') {
        return sendJson(response, 200, { data: [{ id: 'u2', attributes: { cfBundleVersion: '11', state: { state: 'FAILED' } } }] });
      }
      return sendJson(response, 200, {
        data: [{ id: 'u1', attributes: { cfBundleVersion: '9', state: { state: 'COMPLETE' } } }],
        links: { next: `${server.baseUrl}/v1/apps/app-1/buildUploads?cursor=second` },
      });
    }
    throw new Error(`Unexpected ${request.method} ${request.url}`);
  });
  t.after(server.close);
  const client = testClient(server.baseUrl);
  assert.equal(await nextBuildNumber(client, 'example.app'), 12);
  assert.equal(await nextBuildNumber(client, 'example.app', '12'), 12);
  await assert.rejects(nextBuildNumber(client, 'example.app', '11'), /observed ASC maximum 11/);
  assert.equal(server.serverErrors.length, 0);
  assert.equal(server.requests.every((request) => request.headers.authorization?.startsWith('Bearer ')), true);
});

test('next build returns 3 when no cloud history is visible', async (t) => {
  const server = await startMockServer((request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (url.pathname === '/v1/apps') return sendJson(response, 200, { data: [{ id: 'app-1', type: 'apps' }] });
    if (url.pathname === '/v1/builds' || url.pathname === '/v1/apps/app-1/buildUploads') {
      return sendJson(response, 200, { data: [] });
    }
    throw new Error(`Unexpected ${request.url}`);
  });
  t.after(server.close);
  assert.equal(await nextBuildNumber(testClient(server.baseUrl), 'example.app'), 3);
});

test('Build Uploads sends exact chunks, commits whole-file MD5, and polls to COMPLETE', async (t) => {
  const directory = await mkdtemp(join(tmpdir(), 'asc-upload-test-'));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const ipaPath = join(directory, 'Duomu.ipa');
  const contents = Buffer.from('fake-ipa-contents');
  await writeFile(ipaPath, contents);
  const uploadedChunks = [];
  let polls = 0;
  const server = await startMockServer((request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (url.pathname === '/v1/apps') return sendJson(response, 200, { data: [{ id: 'app-1', type: 'apps' }] });
    if (url.pathname === '/v1/buildUploads' && request.method === 'POST') {
      assert.deepEqual(request.json().data.attributes, {
        cfBundleShortVersionString: '1.2.3', cfBundleVersion: '12', platform: 'IOS',
      });
      assert.deepEqual(request.json().data.relationships.app.data, { type: 'apps', id: 'app-1' });
      return sendJson(response, 201, { data: { type: 'buildUploads', id: 'upload-1' } });
    }
    if (url.pathname === '/v1/buildUploadFiles' && request.method === 'POST') {
      const body = request.json();
      assert.equal(body.data.attributes.fileSize, contents.length);
      assert.equal(body.data.attributes.uti, 'com.apple.ipa');
      assert.equal(body.data.relationships.buildUpload.data.id, 'upload-1');
      return sendJson(response, 201, {
        data: {
          type: 'buildUploadFiles',
          id: 'file-1',
          attributes: {
            uploadOperations: [
              { url: `${server.baseUrl}/chunks/1`, method: 'PUT', offset: 0, length: 5, partNumber: 1, requestHeaders: [{ name: 'x-chunk', value: 'one' }] },
              { url: `${server.baseUrl}/chunks/2`, method: 'PUT', offset: 5, length: contents.length - 5, partNumber: 2, requestHeaders: [{ name: 'x-chunk', value: 'two' }] },
            ],
          },
        },
      });
    }
    if (url.pathname.startsWith('/chunks/')) {
      assert.equal(request.headers.authorization, undefined);
      uploadedChunks.push({ chunk: request.headers['x-chunk'], body: request.body });
      response.writeHead(200).end();
      return;
    }
    if (url.pathname === '/v1/buildUploadFiles/file-1' && request.method === 'PATCH') {
      const attributes = request.json().data.attributes;
      assert.equal(attributes.uploaded, true);
      assert.deepEqual(attributes.sourceFileChecksums, {
        composite: { algorithm: 'MD5', hash: createHash('md5').update(contents).digest('hex') },
      });
      return sendJson(response, 200, { data: { type: 'buildUploadFiles', id: 'file-1' } });
    }
    if (url.pathname === '/v1/buildUploads/upload-1' && request.method === 'GET') {
      polls += 1;
      const state = polls === 1 ? 'PROCESSING' : 'COMPLETE';
      return sendJson(response, 200, { data: { id: 'upload-1', attributes: { state: { state } } } });
    }
    throw new Error(`Unexpected ${request.method} ${request.url}`);
  });
  t.after(server.close);
  const result = await uploadIpa({
    client: testClient(server.baseUrl),
    bundleId: 'example.app',
    version: '1.2.3',
    buildNumber: '12',
    ipaPath,
    pollIntervalMs: 1,
  });
  assert.equal(result.state, 'COMPLETE');
  assert.equal(result.uploadId, 'upload-1');
  assert.equal(result.appId, 'app-1');
  assert.equal(result.ipaSha256, createHash('sha256').update(contents).digest('hex'));
  assert.deepEqual(uploadedChunks.map((item) => item.chunk), ['one', 'two']);
  assert.equal(Buffer.concat(uploadedChunks.map((item) => item.body)).equals(contents), true);
  assert.equal(server.serverErrors.length, 0);
});

test('a FAILED build upload never reports success', async (t) => {
  const directory = await mkdtemp(join(tmpdir(), 'asc-failed-test-'));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const ipaPath = join(directory, 'Duomu.ipa');
  await writeFile(ipaPath, 'ipa');
  const server = await startMockServer((request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (url.pathname === '/v1/apps') return sendJson(response, 200, { data: [{ id: 'app-1' }] });
    if (url.pathname === '/v1/buildUploads' && request.method === 'POST') return sendJson(response, 201, { data: { id: 'upload-1' } });
    if (url.pathname === '/v1/buildUploadFiles' && request.method === 'POST') {
      return sendJson(response, 201, { data: { id: 'file-1', attributes: { uploadOperations: [{ url: `${server.baseUrl}/chunk`, offset: 0, length: 3 }] } } });
    }
    if (url.pathname === '/chunk') return response.writeHead(200).end();
    if (url.pathname === '/v1/buildUploadFiles/file-1') return sendJson(response, 200, { data: { id: 'file-1' } });
    if (url.pathname === '/v1/buildUploads/upload-1') {
      return sendJson(response, 200, { data: { id: 'upload-1', attributes: { state: { state: 'FAILED', errors: [{ detail: 'invalid IPA' }] } } } });
    }
    throw new Error(`Unexpected ${request.method} ${request.url}`);
  });
  t.after(server.close);
  await assert.rejects(uploadIpa({
    client: testClient(server.baseUrl), bundleId: 'example.app', version: '1.0.0', buildNumber: '3', ipaPath,
  }), /FAILED.*invalid IPA/);
});
