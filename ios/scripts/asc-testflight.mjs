#!/usr/bin/env node

import { readFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import {
  AscClient,
  DEFAULT_BETA_LOCALE,
  DEFAULT_POLL_INTERVAL_MS,
  DEFAULT_TIMEOUT_MS,
  nextBuildNumber,
  uploadIpa,
} from './asc-client.mjs';
import { distributeBuildToBetaGroups, parseBetaGroupNames } from './asc-beta.mjs';

const USAGE = `Usage:
  node ios/scripts/asc-testflight.mjs next-build-number --bundle-id ID --key-id ID --private-key-path PATH [--issuer-id ID] [--build-number N]
  node ios/scripts/asc-testflight.mjs upload --ipa PATH --bundle-id ID --version X.Y.Z --build-number N --key-id ID --private-key-path PATH [--issuer-id ID] [--beta-groups NAMES] [--what-to-test TEXT] [--locale LOCALE]

Authentication uses a team key when --issuer-id is present, otherwise an individual key.
Beta group names are comma-separated. External distribution is skipped without --beta-groups.
`;

function required(values, name) {
  const value = values[name];
  if (typeof value !== 'string' || !value.trim()) throw new Error(`--${name} is required`);
  return value.trim();
}

function integerOption(values, name, fallback) {
  const text = values[name];
  if (text === undefined) return fallback;
  if (!/^[1-9][0-9]*$/.test(text)) throw new Error(`--${name} must be a positive integer`);
  const value = Number(text);
  if (!Number.isSafeInteger(value)) throw new Error(`--${name} is too large`);
  return value;
}

export async function main(args = process.argv.slice(2)) {
  const { values, positionals } = parseArgs({
    args,
    allowPositionals: true,
    options: {
      help: { type: 'boolean', short: 'h', default: false },
      'bundle-id': { type: 'string' },
      'key-id': { type: 'string' },
      'private-key-path': { type: 'string' },
      'issuer-id': { type: 'string', default: '' },
      'build-number': { type: 'string', default: '' },
      ipa: { type: 'string' },
      version: { type: 'string', default: '' },
      'beta-groups': { type: 'string', default: '' },
      'what-to-test': { type: 'string', default: '' },
      locale: { type: 'string', default: DEFAULT_BETA_LOCALE },
      'timeout-ms': { type: 'string' },
      'poll-interval-ms': { type: 'string' },
    },
  });
  if (values.help) {
    process.stdout.write(USAGE);
    return;
  }
  if (positionals.length !== 1 || !['next-build-number', 'upload'].includes(positionals[0])) {
    throw new Error(`Expected one command: next-build-number or upload\n${USAGE}`);
  }
  const command = positionals[0];
  const bundleId = required(values, 'bundle-id');
  const privateKeyP8 = await readFile(required(values, 'private-key-path'), 'utf8');
  const client = new AscClient({
    keyId: required(values, 'key-id'),
    privateKeyP8,
    issuerId: values['issuer-id'],
  });
  if (command === 'next-build-number') {
    const selected = await nextBuildNumber(client, bundleId, values['build-number']);
    process.stdout.write(`${selected}\n`);
    return;
  }

  const version = required(values, 'version');
  const buildNumber = required(values, 'build-number');
  const timeoutMs = integerOption(values, 'timeout-ms', DEFAULT_TIMEOUT_MS);
  const pollIntervalMs = integerOption(values, 'poll-interval-ms', DEFAULT_POLL_INTERVAL_MS);
  const deadline = Date.now() + timeoutMs;
  const remainingTimeout = () => {
    const remaining = deadline - Date.now();
    if (remaining <= 0) throw new Error(`ASC upload and beta distribution exceeded ${timeoutMs}ms`);
    return remaining;
  };
  const result = await uploadIpa({
    client,
    bundleId,
    version,
    buildNumber,
    ipaPath: required(values, 'ipa'),
    timeoutMs: remainingTimeout(),
    pollIntervalMs,
  });
  const betaGroups = parseBetaGroupNames(values['beta-groups']);
  if (betaGroups.length > 0) {
    result.betaDistribution = await distributeBuildToBetaGroups({
      client,
      bundleId,
      appId: result.appId,
      version,
      buildNumber,
      betaGroups,
      whatsNew: values['what-to-test'],
      locale: values.locale,
      timeoutMs: remainingTimeout(),
      pollIntervalMs,
    });
  }
  process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main().catch((error) => {
    process.stderr.write(`error: ${error.message}\n`);
    process.exitCode = 1;
  });
}
