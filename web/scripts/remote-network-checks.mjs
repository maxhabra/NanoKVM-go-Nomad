import assert from 'node:assert/strict';
import test from 'node:test';

import { loadModule } from './test-module.mjs';

export function testRemoteNetworkService(service, label) {
  test(label + ' ships complete messages for all supported languages', () => {
    const path = 'src/pages/desktop/menu/settings/remote-network/components/' + service;
    const messages = loadModule(path + '/messages.ts')[service + 'Messages'];
    const { supportedLanguageKeys } = loadModule('src/i18n/locale.ts', () => ({}));
    assert.deepEqual(Object.keys(messages).sort(), [...supportedLanguageKeys].sort());
    const keys = Object.keys(messages.en).sort();
    assert.ok(keys.length > 0, 'empty English bundle');
    for (const [language, bundle] of Object.entries(messages)) {
      assert.deepEqual(Object.keys(bundle).sort(), keys, language);
      for (const [key, value] of Object.entries(bundle)) {
        assert.ok(typeof value === 'string' && value.trim(), language + '.' + key);
      }
    }
  });

  test(
    label + ' protection requires verification when its policy is enabled or missing',
    async () => {
      const policy = {
        ssh: false,
        tailscale: false,
        mcp: false,
        targetPower: false,
        nanoKVMRestart: false,
        deleteImage: false,
        screenTimelapse: false
      };
      let enabled = true;
      const gate = loadModule('src/lib/protection-challenge.ts', {
        '@/api/auth.ts': {
          getTwoFactorStatus: async () => ({ code: 0, data: { enabled } }),
          getTwoFactorProtection: async () => ({
            code: 0,
            data: {
              policy,
              authorizationExpiresIn: 0,
              mcpAuthorizationExpiresIn: 0,
              screenTimelapseAuthorizationExpiresIn: 0
            }
          })
        }
      });
      assert.equal((await gate.resolveProtectionRequiresChallenge(service)).requireChallenge, true);
      policy[service] = false;
      assert.equal(
        (await gate.resolveProtectionRequiresChallenge(service)).requireChallenge,
        false
      );
      policy[service] = true;
      assert.equal((await gate.resolveProtectionRequiresChallenge(service)).requireChallenge, true);
      assert.equal(
        (await gate.resolveProtectionRequiresChallenge('tailscale')).requireChallenge,
        false
      );
      enabled = false;
      assert.equal(
        (await gate.resolveProtectionRequiresChallenge(service)).requireChallenge,
        false
      );
    }
  );
}
