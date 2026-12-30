import assert from 'node:assert/strict';
import test from 'node:test';

import { testRemoteNetworkService } from './remote-network-checks.mjs';
import { loadModule } from './test-module.mjs';

const component = 'src/pages/desktop/menu/settings/remote-network/components/zerotier';

test('Network IDs are normalized and malformed IDs cannot be submitted', () => {
  const { normalizeNetworkID } = loadModule(`${component}/model.ts`);
  assert.equal(normalizeNetworkID(' 0123456789ABCDEF '), '0123456789abcdef');
  for (const value of [
    '',
    '0000000000000000',
    '0123456789abcdeg',
    '0123456789abcde',
    '../0123456789abcd',
    '0123456789abcdef/extra'
  ])
    assert.equal(normalizeNetworkID(value), undefined);
});

test('ZeroTier distinguishes service availability from usable network membership', () => {
  const { toRemoteNetworkStatus, networkMessageKey, errorMessageKey } = loadModule(
    `${component}/model.ts`
  );
  for (const [state, expected] of [
    ['notInstalled', 'off'],
    ['stopped', 'off'],
    ['noNetworks', 'off'],
    ['connecting', 'busy'],
    ['installing', 'busy'],
    ['connected', 'on'],
    ['offline', 'bad'],
    ['error', 'bad']
  ])
    assert.equal(toRemoteNetworkStatus({ state, busy: false }), expected);
  assert.equal(toRemoteNetworkStatus({ state: 'connected', busy: true }), 'busy');
  assert.equal(networkMessageKey('ACCESS_DENIED'), 'zerotier.denied');
  assert.equal(networkMessageKey('REQUESTING_CONFIGURATION'), 'zerotier.requesting');
  assert.equal(networkMessageKey('WAITING_ADDRESS'), 'zerotier.waitingAddress');
  assert.equal(networkMessageKey('unknown'), 'zerotier.error');
  assert.equal(errorMessageKey('private local API output'), 'zerotier.failed');
});

testRemoteNetworkService('zerotier', 'ZeroTier');
