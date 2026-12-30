import assert from 'node:assert/strict';
import test from 'node:test';

import { testRemoteNetworkService } from './remote-network-checks.mjs';
import { loadModule } from './test-module.mjs';

const component = 'src/pages/desktop/menu/settings/remote-network/components/frp';

test('FRP badge distinguishes installation, pending connection and active forwarding', () => {
  const { toRemoteNetworkStatus } = loadModule(`${component}/model.ts`);
  for (const [state, expected] of [
    ['notInstalled', 'off'],
    ['notConfigured', 'off'],
    ['stopped', 'off'],
    ['installing', 'busy'],
    ['connecting', 'busy'],
    ['connected', 'on'],
    ['error', 'bad']
  ])
    assert.equal(toRemoteNetworkStatus({ state, busy: false }), expected);
  assert.equal(toRemoteNetworkStatus({ state: 'connected', busy: true }), 'busy');
});

test('form rejects missing server, invalid ports and conflicting control and public ports', () => {
  const { validateConfig, errorMessageKey } = loadModule(`${component}/model.ts`);
  const valid = { serverAddr: 'frp.example.com', serverPort: 7000, remotePort: 8443 };
  assert.equal(validateConfig(valid), undefined);
  assert.equal(validateConfig({ ...valid, serverAddr: ' ' }), 'invalidServer');
  for (const remotePort of [0, -1, 65536, 1.5, 7000, NaN]) {
    assert.equal(validateConfig({ ...valid, remotePort }), 'invalidPort');
  }
  assert.equal(errorMessageKey('untrusted server response'), 'frp.failed');
});

test('saving unrelated fields omits the stored secret while an explicit empty token clears it', () => {
  const calls = [];
  const api = loadModule('src/api/extensions/frp.ts', {
    '@/lib/http.ts': { http: { post: (...args) => calls.push(args) } }
  });
  const form = { serverAddr: 'frp.example.com', serverPort: 7000, remotePort: 8443 };
  api.setConfig(form, 'challenge');
  assert.equal(calls[0][0], '/api/extensions/frp/config');
  assert.equal(Object.hasOwn(calls[0][1], 'token'), false);
  assert.equal(calls[0][1].challenge, 'challenge');
  api.setConfig({ ...form, token: '' });
  assert.equal(calls[1][1].token, '');
});

testRemoteNetworkService('frp', 'FRP');
