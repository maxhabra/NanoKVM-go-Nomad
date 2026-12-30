import assert from 'node:assert/strict';
import path from 'node:path';
import test from 'node:test';
import semver from 'semver';

import { loadComponent } from './hook-harness.mjs';
import { loadModule } from './test-module.mjs';

const dir = 'src/pages/desktop/menu/settings/update';
const version = loadModule('src/lib/version.ts', { semver });
const branding = {
  installedNomad: { version: '0.2.7', build: 3, firmware: 'v1.0.10' },
  projectUrl: 'https://github.com/maxhabra/NanoKVM-go-Nomad'
};
const idle = {
  operationId: '',
  source: '',
  version: '',
  phase: 'idle',
  progress: 0,
  errorCode: '',
  startedAt: '',
  updatedAt: ''
};
const ok = (data) => ({ code: 0, data });
const offline = () => {
  throw new Error('offline');
};
const stable = { version: '0.2.7', build: 4, firmware: 'v1.0.10' };
const official = { current: 'v0.2.7', latest: '0.2.8', firmware: 'v1.0.11' };
const translate = (key) => key;
const flush = () => new Promise((resolve) => setImmediate(resolve));

function releaseChecks(api) {
  return loadModule(`${dir}/releases.ts`, {
    semver,
    '@/api/application.ts': api,
    '@/lib/branding.ts': branding,
    '@/lib/version.ts': version
  });
}

test('Nomad compares the base version before the numeric build', async () => {
  for (const [base, build, expected] of [
    ['0.2.7', 12, true],
    ['0.2.7', 3, false],
    ['0.2.7', 2, false],
    ['0.2.6', 99, false],
    ['0.2.10', 1, true],
    ['1.0.0', 1, true]
  ]) {
    const checks = releaseChecks({ getNomadRelease: async () => ok({ version: base, build }) });
    assert.equal((await checks.checkNomadRelease()).available, expected, `${base} #${build}`);
  }
  for (const data of [null, {}, { version: '0.2.8-beta', build: 1 }, { ...stable, build: -1 }]) {
    const checks = releaseChecks({ getNomadRelease: async () => ok(data) });
    assert.equal(await checks.checkNomadRelease(), null);
  }
});

async function panel(t, online, nomad, server = '') {
  const requests = [];
  const confirmations = [];
  const http = {
    async get(url) {
      requests.push(url);
      switch (url) {
        case '/api/application/update/status':
          return ok(idle);
        case '/api/application/version':
          return online();
        case '/api/application/nomad':
          return nomad();
        default:
          throw new Error(url);
      }
    },
    request(config) {
      requests.push(config.url);
      return new Promise(() => {});
    }
  };
  const api = loadModule('src/api/application.ts', { '@/lib/http.ts': { http } });
  const component = loadComponent(
    path.resolve(import.meta.dirname, '..', dir, 'index.tsx'),
    'Update',
    {
      '@ant-design/icons': {},
      antd: {
        Button: 'Button',
        Modal: { useModal: () => [{ confirm: (opts) => confirmations.push(opts) }, null] }
      },
      'lucide-react': {},
      clsx: () => '',
      'react-i18next': { useTranslation: () => ({ t: translate }) },
      '@/api/application.ts': api,
      '@/api/vm.ts': { getInfo: async () => ok({ image: 'v1.0.9', application: 'v0.2.7' }) },
      '@/lib/branding.ts': branding,
      '@/lib/version.ts': version,
      '@/lib/websocket.ts': { client: { on: () => () => {} } },
      '@/components/ui/button-base.tsx': { ButtonBase: 'ButtonBase' },
      './model.ts': loadModule(`${dir}/model.ts`, {}, { setTimeout, clearTimeout }),
      './preview.tsx': {},
      './release-row.tsx': { ReleaseRow: 'ReleaseRow' },
      './releases.ts': releaseChecks(api),
      './server.tsx': { UpdateServer: 'UpdateServer' },
      './signature-verification.tsx': {},
      './updating.tsx': {}
    }
  );
  t.after(component.cleanup);
  const render = () => component.render({ setIsLocked: () => {} });
  render()
    .find((n) => n.type === 'UpdateServer')
    .props.onServerChange(server);
  await flush();
  const nodes = render();
  const rows = nodes.filter((n) => n.type === 'ReleaseRow').map((n) => n.props);
  const button = (key) =>
    nodes.find((n) => n.type === 'Button' && n.props.children === 'settings.update.' + key)?.props;
  assert.deepEqual(requests, [
    '/api/application/update/status',
    '/api/application/nomad',
    '/api/application/version'
  ]);
  assert.equal(nodes.find((n) => n.type === 'ButtonBase').props.disabled, false);
  assert.equal(
    nodes.find((n) => n.type === 'a').props.href,
    branding.projectUrl + '/releases/latest'
  );
  assert.deepEqual(
    nodes.filter((n) => n.type === 'dd').map((n) => [n.props.children].flat().join('')),
    ['v1.0.9', '0.2.7', 'Build #3']
  );
  return { rows, button, confirmations, requests };
}

test('only Sipeed offers install and it requires a separate warning confirmation', async (t) => {
  const { rows, button, confirmations, requests } = await panel(
    t,
    () => ok(official),
    () => ok({ ...stable, build: 2 })
  );
  assert.equal(rows[0].name, 'settings.update.release.official');
  assert.equal(rows[0].available, true);
  assert.equal(rows[0].firmware, 'v1.0.11');
  assert.equal(rows[1].available, false);
  assert.equal(rows[1].latest, '0.2.7 · Build #2');
  assert.equal(button('install').disabled, false);
  button('install').onClick();
  assert.equal(confirmations[0].content, 'settings.update.release.warning');
  assert.equal(requests.length, 3);
  confirmations[0].onOk();
  assert.equal(requests[3], '/api/application/update');
});

test('Nomad alone has a newer build, with manual installation and a named custom source', async (t) => {
  const { rows, button } = await panel(
    t,
    () => ok({ ...official, latest: '0.2.7' }),
    () => ok(stable),
    'https://example.invalid'
  );
  assert.equal(rows[0].name, 'settings.update.server.title');
  assert.equal(rows[0].available, false);
  assert.equal(rows[1].available, true);
  assert.equal(rows[1].firmware, 'v1.0.10');
  assert.equal(button('install'), undefined);
});

for (const [sipeed, nomad] of [
  [true, false],
  [false, true],
  [false, false]
]) {
  test(`independent results with online server=${sipeed} and GitHub=${nomad}`, async (t) => {
    const { rows, button } = await panel(
      t,
      sipeed ? () => ok(official) : offline,
      nomad ? () => ok(stable) : () => ({ code: -1 })
    );
    assert.equal(rows[0].latest, sipeed ? '0.2.8' : undefined);
    assert.equal(rows[1].latest, nomad ? '0.2.7 · Build #4' : undefined);
    assert.ok(rows.every((row) => !row.checking));
    assert.equal(!!button('install'), sipeed);
    assert.equal(button('retry').disabled, false);
  });
}

test('a slow GitHub check leaves the server result and offline update usable', async (t) => {
  const { rows, button } = await panel(
    t,
    () => ok(official),
    () => new Promise(() => {})
  );
  assert.equal(rows[1].checking, true);
  assert.equal(button('install').disabled, false);
});

test('release labels distinguish unavailable, checking, current and newer releases', () => {
  const row = loadComponent(
    path.resolve(import.meta.dirname, '..', dir, 'release-row.tsx'),
    'ReleaseRow',
    {
      antd: { Tag: 'Tag' }
    }
  );
  for (const [props, expected] of [
    [{ checking: true }, 'checking'],
    [{ checking: false }, 'unavailable'],
    [{ latest: '0.2.7', available: false }, 'current'],
    [{ latest: '0.2.8', available: true }, 'available']
  ]) {
    const tag = row.render({ name: 'Nomad', ...props }).find((n) => n.type === 'Tag');
    assert.equal(tag.props.children, 'settings.update.release.' + expected);
  }
});
