import assert from 'node:assert/strict';
import test from 'node:test';
import { distributeBuildToBetaGroups, parseBetaGroupNames } from '../asc-beta.mjs';
import { sendJson, startMockServer, testClient } from './helpers.mjs';

async function betaFixture(t, overrides = {}) {
  const state = {
    buildProcessingState: 'VALID',
    processingPolls: 0,
    externalBuildState: 'READY_FOR_BETA_TESTING',
    detailTransientPolls: 0,
    detailMissingPolls: 0,
    autoNotifyEnabled: false,
    localization: { id: 'localization-1', locale: 'en-US', whatsNew: 'Old notes' },
    groups: [
      { type: 'betaGroups', id: 'group-1', attributes: { name: 'External Testers', isInternalGroup: false } },
      { type: 'betaGroups', id: 'group-2', attributes: { name: 'QA', isInternalGroup: false } },
      { type: 'betaGroups', id: 'internal', attributes: { name: 'Internal', isInternalGroup: true } },
    ],
    groupBuilds: { 'group-1': [], 'group-2': ['build-1'] },
    failAssociation: false,
    reviewSubmissions: 0,
    notifications: 0,
    ...overrides,
  };
  const server = await startMockServer((request, response) => {
    const url = new URL(request.url, 'http://localhost');
    const path = url.pathname;
    if (path === '/v1/apps') return sendJson(response, 200, { data: [{ type: 'apps', id: 'app-1' }] });
    if (path === '/v1/builds' && request.method === 'GET') {
      assert.equal(url.searchParams.get('filter[app]'), 'app-1');
      assert.equal(url.searchParams.get('filter[version]'), '12');
      assert.equal(url.searchParams.get('filter[preReleaseVersion.version]'), '1.2.3');
      let processingState = state.buildProcessingState;
      if (state.processingPolls > 0) {
        state.processingPolls -= 1;
        processingState = 'PROCESSING';
      }
      return sendJson(response, 200, {
        data: [{ type: 'builds', id: 'build-1', attributes: { version: '12', processingState, expired: false } }],
      });
    }
    if (path === '/v1/apps/app-1/betaGroups') return sendJson(response, 200, { data: state.groups });
    if (path === '/v1/builds/build-1/buildBetaDetail') {
      if (state.detailMissingPolls > 0) {
        state.detailMissingPolls -= 1;
        return sendJson(response, 200, { data: null });
      }
      let externalBuildState = state.externalBuildState;
      if (state.detailTransientPolls > 0) {
        state.detailTransientPolls -= 1;
        externalBuildState = 'PROCESSING';
      }
      return sendJson(response, 200, {
        data: {
          type: 'buildBetaDetails',
          id: 'detail-1',
          attributes: { autoNotifyEnabled: state.autoNotifyEnabled, externalBuildState },
        },
      });
    }
    if (path === '/v1/builds/build-1/betaBuildLocalizations' && request.method === 'GET') {
      return sendJson(response, 200, { data: state.localization ? [{
        type: 'betaBuildLocalizations', id: state.localization.id, attributes: state.localization,
      }] : [] });
    }
    if (path.startsWith('/v1/betaBuildLocalizations/') && request.method === 'PATCH') {
      assert.equal(request.json().data.attributes.whatsNew, 'New fixes');
      state.localization.whatsNew = 'New fixes';
      return sendJson(response, 200, { data: { id: state.localization.id } });
    }
    if (path === '/v1/betaBuildLocalizations' && request.method === 'POST') {
      const body = request.json().data;
      state.localization = { id: 'localization-new', ...body.attributes };
      assert.equal(body.relationships.build.data.id, 'build-1');
      return sendJson(response, 201, { data: { id: 'localization-new' } });
    }
    if (path === '/v1/buildBetaDetails/detail-1' && request.method === 'PATCH') {
      assert.equal(request.json().data.attributes.autoNotifyEnabled, true);
      state.autoNotifyEnabled = true;
      return sendJson(response, 200, { data: { id: 'detail-1' } });
    }
    const relationship = path.match(/^\/v1\/betaGroups\/([^/]+)\/relationships\/builds$/);
    if (relationship && request.method === 'GET') {
      const ids = state.groupBuilds[relationship[1]] ?? [];
      return sendJson(response, 200, { data: ids.map((id) => ({ type: 'builds', id })) });
    }
    if (relationship && request.method === 'POST') {
      if (state.failAssociation) return sendJson(response, 409, { errors: [{ detail: 'simulated conflict' }] });
      assert.deepEqual(request.json(), { data: [{ type: 'builds', id: 'build-1' }] });
      state.groupBuilds[relationship[1]].push('build-1');
      return response.writeHead(204).end();
    }
    if (path === '/v1/betaAppReviewSubmissions' && request.method === 'POST') {
      assert.equal(request.json().data.relationships.build.data.id, 'build-1');
      state.reviewSubmissions += 1;
      state.externalBuildState = 'WAITING_FOR_BETA_REVIEW';
      return sendJson(response, 201, { data: { id: 'review-1' } });
    }
    if (path === '/v1/buildBetaNotifications' && request.method === 'POST') {
      assert.equal(request.json().data.relationships.build.data.id, 'build-1');
      state.notifications += 1;
      return sendJson(response, 201, { data: { id: 'notification-1' } });
    }
    throw new Error(`Unexpected ${request.method} ${request.url}`);
  });
  t.after(server.close);
  return { server, state };
}

function distribute(server, overrides = {}) {
  const { betaGroups = 'External Testers,QA', ...remaining } = overrides;
  return distributeBuildToBetaGroups({
    client: testClient(server.baseUrl),
    bundleId: 'example.app',
    version: '1.2.3',
    buildNumber: '12',
    betaGroups: parseBetaGroupNames(betaGroups),
    whatsNew: 'New fixes',
    pollIntervalMs: 1,
    ...remaining,
  });
}

function writeRequests(server) {
  return server.requests.filter((request) => request.method !== 'GET');
}

test('beta group parsing trims, ignores empty entries, and deduplicates names', () => {
  assert.deepEqual(parseBetaGroupNames(' External Testers, QA,External Testers,, '), ['External Testers', 'QA']);
  assert.deepEqual(parseBetaGroupNames(''), []);
});

test('external distribution waits for VALID, updates notes, binds groups idempotently, and avoids duplicate writes', async (t) => {
  const { server, state } = await betaFixture(t, { processingPolls: 1, detailTransientPolls: 1, detailMissingPolls: 1 });
  const first = await distribute(server);
  assert.equal(first.buildId, 'build-1');
  assert.equal(first.processingState, 'VALID');
  assert.equal(first.localization, 'updated');
  assert.deepEqual(first.groups.map((group) => group.status), ['associated', 'already-associated']);
  assert.equal(first.notification, 'automatic');
  assert.equal(first.betaReviewSubmitted, false);
  assert.equal(state.autoNotifyEnabled, true);
  assert.equal(state.localization.whatsNew, 'New fixes');
  assert.equal(state.notifications, 0);
  const writesAfterFirst = writeRequests(server).length;
  assert.ok(writesAfterFirst > 0);

  const second = await distribute(server);
  assert.equal(second.localization, 'unchanged');
  assert.deepEqual(second.groups.map((group) => group.status), ['already-associated', 'already-associated']);
  assert.equal(second.notification, 'already-enabled');
  assert.equal(writeRequests(server).length, writesAfterFirst);
  assert.equal(server.serverErrors.length, 0);
});

test('beta review is submitted once and pending review is never reported as distributed', async (t) => {
  const { server, state } = await betaFixture(t, {
    externalBuildState: 'READY_FOR_BETA_SUBMISSION',
    autoNotifyEnabled: true,
    localization: null,
    groupBuilds: { 'group-1': ['build-1'], 'group-2': ['build-1'] },
  });
  const first = await distribute(server, { whatsNew: '' });
  assert.equal(first.betaReviewSubmitted, true);
  assert.equal(first.externalBuildState, 'WAITING_FOR_BETA_REVIEW');
  assert.equal(first.notification, 'pending-beta-review');
  assert.equal(state.reviewSubmissions, 1);
  const writesAfterFirst = writeRequests(server).length;
  const second = await distribute(server, { whatsNew: '' });
  assert.equal(second.betaReviewSubmitted, false);
  assert.equal(second.externalBuildState, 'WAITING_FOR_BETA_REVIEW');
  assert.equal(state.reviewSubmissions, 1);
  assert.equal(writeRequests(server).length, writesAfterFirst);
  assert.equal(server.requests.every((request) => !request.url.startsWith('/v1/appStoreVersions')), true);
  assert.equal(server.requests.every((request) => !request.url.startsWith('/v1/reviewSubmissions')), true);
});

test('an already-associated build with notifications disabled gets one explicit notification', async (t) => {
  const { server, state } = await betaFixture(t, {
    externalBuildState: 'BETA_APPROVED',
    localization: null,
    groupBuilds: { 'group-1': ['build-1'], 'group-2': ['build-1'] },
  });
  const first = await distribute(server, { betaGroups: 'External Testers', whatsNew: '' });
  assert.equal(first.notification, 'explicit');
  assert.equal(state.notifications, 1);
  const second = await distribute(server, { betaGroups: 'External Testers', whatsNew: '' });
  assert.equal(second.notification, 'already-enabled');
  assert.equal(state.notifications, 1);
});

test('missing external groups fail before any mutation', async (t) => {
  const { server } = await betaFixture(t);
  await assert.rejects(distribute(server, { betaGroups: 'Missing Group' }), /no matching external group/);
  assert.equal(server.requests.some((request) => request.url.startsWith('/v1/builds?')), false);
  assert.equal(writeRequests(server).length, 0);
});

test('association conflicts include the group name and are not hidden', async (t) => {
  const { server } = await betaFixture(t, {
    autoNotifyEnabled: true,
    localization: null,
    failAssociation: true,
    groupBuilds: { 'group-1': [], 'group-2': ['build-1'] },
  });
  await assert.rejects(distribute(server, {
    betaGroups: 'External Testers', whatsNew: '',
  }), /External Testers.*simulated conflict/);
});
