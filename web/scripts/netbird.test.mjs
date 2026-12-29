import assert from 'node:assert/strict';
import test from 'node:test';

import { testRemoteNetworkService } from './remote-network-checks.mjs';
import { loadModule } from './test-module.mjs';

const component = 'src/pages/desktop/menu/settings/remote-network/components/netbird';

test('NetBird distinguishes authorization, connectivity, and failed login', () => {
  const { toRemoteNetworkStatus, errorMessageKey } = loadModule(`${component}/model.ts`);
  for (const [state, expected] of [
    ['notInstalled', 'off'],
    ['notLogin', 'off'],
    ['stopped', 'off'],
    ['installing', 'busy'],
    ['authorizing', 'busy'],
    ['connecting', 'busy'],
    ['connected', 'on'],
    ['offline', 'bad'],
    ['error', 'bad']
  ])
    assert.equal(toRemoteNetworkStatus({ state, busy: false, error: '' }), expected);
  assert.equal(toRemoteNetworkStatus({ state: 'notLogin', error: 'loginExpired' }), 'bad');
  assert.equal(toRemoteNetworkStatus({ state: 'connected', busy: true }), 'busy');
  assert.equal(errorMessageKey('loginExpired'), 'netbird.loginExpired');
  assert.equal(errorMessageKey('upstream secret details'), 'netbird.failed');
});

test('NetBird login is available only after enabling a running service', () => {
  const { isLoginAvailable, errorMessageKey } = loadModule(`${component}/model.ts`);
  assert.equal(isLoginAvailable(undefined), false);
  for (const [enabled, running] of [
    [false, false],
    [false, true],
    [true, false]
  ]) {
    assert.equal(isLoginAvailable({ enabled, running }), false);
  }
  assert.equal(isLoginAvailable({ enabled: true, running: true }), true);
  assert.equal(errorMessageKey('startRequired'), 'netbird.startRequired');
});

test('NetBird API exposes only official browser login and forwards action-bound challenges', async () => {
  const requests = [];
  const api = loadModule('src/api/extensions/netbird.ts', {
    '@/lib/http.ts': {
      http: {
        post: (...args) => {
          requests.push(args);
          return Promise.resolve({ code: 0 });
        }
      }
    }
  });
  await api.runAction('login', 'login-proof');
  await api.runAction('login_cancel', 'cancel-proof');
  assert.equal(requests[0][0], '/api/extensions/netbird/login');
  assert.equal(JSON.stringify(requests[0][1]), JSON.stringify({ challenge: 'login-proof' }));
  assert.equal(requests[1][0], '/api/extensions/netbird/login/cancel');
});

testRemoteNetworkService('netbird', 'NetBird');
