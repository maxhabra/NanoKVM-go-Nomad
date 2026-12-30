import assert from 'node:assert/strict';
import test from 'node:test';

import { loadModule } from './test-module.mjs';

const types = loadModule('src/types/index.ts');
const videoStatus = loadModule('src/pages/desktop/screen/video-status.ts', { '@/types': types });
const atomNames = [
  'videoParametersAtom',
  'videoStatusAtom',
  'videoBandwidthWarningAtom',
  'videoVolumeAtom',
  'remoteScreenAspectRatioAtom',
  'videoReconnectingAtom',
  'inputReconnectingAtom',
  'webrtcConnectionFailedAtom'
];
const atoms = Object.fromEntries(atomNames.map((name) => [name, name]));

function createHooks(values) {
  const effects = [];
  const states = [];
  return {
    effects,
    states,
    react: {
      useEffect: (effect) => effects.push(effect),
      useLayoutEffect() {},
      useRef: (current) => ({ current }),
      useState(initial) {
        const index = states.push(initial) - 1;
        return [initial, (value) => (states[index] = value)];
      }
    },
    jotai: {
      useAtomValue: (atom) => values.get(atom),
      useSetAtom: (atom) => (value) => values.set(atom, value),
      useAtom: (atom) => [values.get(atom), (value) => values.set(atom, value)]
    }
  };
}

function environment() {
  const peers = [];
  const sockets = [];
  const timers = new Map();
  let now = 0;
  let timerId = 0;
  let reloads = 0;
  class Socket {
    static CONNECTING = 0;
    static OPEN = 1;
    readyState = 0;
    sent = [];
    constructor() {
      sockets.push(this);
    }
    open() {
      this.readyState = 1;
      this.onopen();
    }
    send(data) {
      this.sent.push(data);
    }
    receive(data) {
      this.onmessage({ data: JSON.stringify(data) });
    }
    close(code = 1006) {
      this.readyState = 3;
      this.onclose?.({ code });
    }
  }
  const scope = {
    AbortController,
    crypto: globalThis.crypto,
    Uint8Array,
    ArrayBuffer,
    Date: class extends Date {
      static now() {
        return now;
      }
    },
    navigator: { onLine: true },
    window: Object.assign(new EventTarget(), {
      sessionStorage: { setItem() {} },
      location: {
        reload() {
          reloads++;
        }
      }
    }),
    document: new EventTarget(),
    console: { info() {}, warn() {} },
    RTCPeerConnection: class {
      connectionState = 'new';
      constructor() {
        peers.push(this);
      }
      addTransceiver() {
        return { sender: {} };
      }
      close() {
        this.connectionState = 'closed';
        this.onconnectionstatechange?.();
      }
    },
    WebSocket: Socket,
    MediaStream: class {},
    setTimeout(callback, delay) {
      timers.set(++timerId, { callback, at: now + delay });
      return timerId;
    },
    clearTimeout: (id) => timers.delete(id)
  };
  const auth = loadModule(
    'src/lib/auth-session.ts',
    { '@/lib/cookie.ts': { removeToken() {} } },
    scope
  );
  const recovery = loadModule(
    'src/lib/connection-recovery.ts',
    { './auth-session.ts': auth },
    scope
  );
  const { client } = loadModule(
    'src/lib/websocket.ts',
    {
      websocket: { w3cwebsocket: Socket },
      '@/lib/service.ts': { getBaseUrl: () => '' },
      './connection-recovery.ts': recovery
    },
    scope
  );
  const session = loadModule(
    'src/pages/desktop/screen/webrtc-session.ts',
    { './video-status.ts': videoStatus },
    scope
  );
  return {
    scope,
    recovery,
    session,
    Socket,
    client,
    sockets,
    peers,
    timers,
    reloads: () => reloads,
    sleep(ms) {
      now += ms;
    },
    advance(ms) {
      const target = now + ms;
      while (timers.size) {
        const [id, timer] = [...timers].sort((a, b) => a[1].at - b[1].at)[0];
        if (timer.at > target) break;
        timers.delete(id);
        now = Math.max(now, timer.at);
        timer.callback();
      }
      now = target;
    }
  };
}

function mountWebrtc(codec) {
  const values = new Map([
    [atoms.videoParametersAtom, { scale: 1 }],
    [atoms.videoVolumeAtom, 0]
  ]);
  const hooks = createHooks(values);
  const env = environment();
  const { peers, sockets, scope, recovery, session, Socket } = env;
  const component = loadModule(
    'src/pages/desktop/screen/webrtc.tsx',
    {
      react: hooks.react,
      jotai: hooks.jotai,
      antd: { Spin: 'Spin' },
      clsx: { __esModule: true, default: () => '' },
      'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
      '@/api/stream.ts': {
        [codec === 'h264' ? 'webrtcH264' : 'webrtcH265']: (resume) =>
          Object.assign(new Socket(), { resume })
      },
      '@/types': types,
      '@/lib/connection-recovery.ts': recovery,
      '@/jotai/screen.ts': atoms,
      '../microphone-context.tsx': { useMicrophone: () => ({ registerAudioTransport() {} }) },
      './audio-volume.ts': { disposeAudioVolumeSynchronization() {} },
      './screen-viewport.tsx': { ScreenViewport: 'ScreenViewport' },
      './use-screen-layout.ts': {
        useScreenLayout: () => ({}),
        usePortalDetectionFromElement() {},
        useScreenSourceSize() {}
      },
      './webrtc-session.ts': session
    },
    scope
  );
  const tree = component.Webrtc({ codec });
  const element = new EventTarget();
  tree.props.children.props.children[0].props.children.props.ref.current = element;
  const cleanups = hooks.effects.map((effect) => effect());
  return {
    failed: () => values.get(atoms.webrtcConnectionFailedAtom),
    loading: () => hooks.states[1],
    ...env,
    retrying: () => values.get(atoms.videoReconnectingAtom),
    connect(state, index = 0) {
      peers[index].connectionState = state;
      peers[index].onconnectionstatechange();
    },
    element,
    frame(index = 0) {
      peers[index].ontrack({ track: { kind: 'video' } });
      Object.assign(element, { readyState: 2, videoWidth: 1280, videoHeight: 720 });
      element.dispatchEvent(new Event('loadeddata'));
    },
    receiveStatus(status, index = 0) {
      sockets[index].onmessage({
        data: JSON.stringify({ event: 'video-status', data: String(status) })
      });
    },
    cleanup: () => cleanups.forEach((cleanup) => cleanup?.())
  };
}

for (const codec of ['h264', 'h265']) {
  test(`${codec}: capture status does not suppress the connection timeout`, () => {
    const screen = mountWebrtc(codec);
    screen.receiveStatus(types.VideoStatus.Normal);
    screen.advance(9999);
    assert.equal(screen.failed(), false);
    screen.advance(1);
    assert.equal(screen.failed(), true);
    assert.equal(screen.loading(), false);
    screen.receiveStatus(types.VideoStatus.Normal);
    assert.equal(screen.failed(), true);
    screen.cleanup();
  });

  test(`${codec}: an established connection cancels the timeout`, () => {
    const screen = mountWebrtc(codec);
    screen.frame(); // Media and transport events may arrive in either order.
    screen.connect('connected');
    screen.advance(10000);
    assert.equal(screen.failed(), false);
    assert.equal(screen.loading(), false);
    screen.cleanup();
  });

  test(`${codec}: a failed connection immediately stops loading and reports failure`, () => {
    const screen = mountWebrtc(codec);
    screen.connect('failed');
    assert.equal(screen.failed(), true);
    assert.equal(screen.loading(), false);
    screen.cleanup();
  });

  test(`${codec}: a late connection clears the timeout warning`, () => {
    const screen = mountWebrtc(codec);
    screen.advance(10000);
    assert.equal(screen.failed(), true);
    screen.connect('connected');
    assert.equal(screen.failed(), true);
    screen.frame();
    assert.equal(screen.failed(), false);
    screen.cleanup();
  });

  test(`${codec}: switching modes clears failure and ignores the old connection`, () => {
    for (const timedOut of [false, true]) {
      const screen = mountWebrtc(codec);
      if (timedOut) screen.advance(10000);
      screen.cleanup();
      screen.connect('failed');
      screen.advance(10000);
      assert.equal(screen.failed(), false);
    }
  });
}

function renderNotice({
  retrying = false,
  failed = false,
  bandwidth = false,
  status = types.VideoStatus.Normal
}) {
  const hooks = createHooks(
    new Map([
      [atoms.webrtcConnectionFailedAtom, failed],
      [atoms.inputReconnectingAtom, retrying],
      [atoms.videoBandwidthWarningAtom, bandwidth],
      [atoms.videoStatusAtom, status]
    ])
  );
  let notice;
  let destroyed = false;
  const { Message } = loadModule(
    'src/pages/desktop/message.tsx',
    {
      react: hooks.react,
      jotai: hooks.jotai,
      antd: {
        message: {
          useMessage: () => [
            { open: (value) => (notice = value), destroy: () => (destroyed = true) },
            null
          ]
        }
      },
      'lucide-react': {
        MonitorXIcon: 'MonitorXIcon',
        MonitorPauseIcon: 'MonitorPauseIcon',
        VideoOffIcon: 'VideoOffIcon'
      },
      'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
      '@/types': types,
      '@/lib/layers.ts': { LAYER_VIDEO_STATUS_MESSAGE: 100 },
      '@/jotai/screen.ts': atoms
    },
    {
      window: { addEventListener() {}, requestAnimationFrame: () => 1 }
    }
  );
  Message();
  hooks.effects.forEach((effect) => effect());
  return { notice, destroyed, text: notice?.content.props.children.props.children };
}

test('the Direct-mode hint persists even when a bandwidth warning is active', () => {
  const result = renderNotice({ failed: true, bandwidth: true });
  assert.equal(result.text, 'screen.webrtcConnectionFailed');
  assert.equal(result.notice.duration, 0);
  assert.equal(result.destroyed, false);
});

test('connection failure takes precedence over capture status', () => {
  const result = renderNotice({ failed: true, status: types.VideoStatus.NoImage });
  assert.equal(result.text, 'screen.webrtcConnectionFailed');
});

test('successful connections preserve the existing video-status messages', () => {
  assert.equal(renderNotice({}).destroyed, true);
  assert.equal(renderNotice({ status: types.VideoStatus.NoImage }).text, 'screen.noSignal');
  assert.equal(renderNotice({ bandwidth: true }).notice.duration, 2);
});

test('reconnection notice persists through bandwidth and video failure warnings', () => {
  const result = renderNotice({ retrying: true, failed: true, bandwidth: true });
  assert.equal(result.text, 'screen.reconnecting');
  assert.equal(result.notice.duration, 0);
});

for (const codec of ['h264', 'h265']) {
  test(codec + ' keeps retrying until the connected replacement has a current frame', () => {
    const s = mountWebrtc(codec);
    s.connect('connected');
    s.frame();
    s.sockets[0].close();
    s.advance(1000);
    const socket = s.sockets[1];
    socket.open();
    s.receiveStatus(types.VideoStatus.Normal, 1);
    s.connect('connected', 2);
    s.peers[2].ontrack({ track: { kind: 'video' } });
    s.element.dispatchEvent(new Event('playing'));
    for (let i = 0; i < 2; i++) {
      socket.receive({ event: 'heartbeat', data: '' });
      assert.equal(s.retrying(), true);
      s.advance(10000);
    }
    assert.equal(s.peers[2].connectionState, 'closed');
    s.advance(2000);
    assert.equal(s.sockets.length, 3);
    s.connect('connected', 4);
    s.frame(2); // Stale callback from the timed-out attempt.
    assert.equal(s.retrying(), true);
    s.frame(4);
    assert.equal(s.retrying(), false);
    s.advance(21000);
    assert.equal(s.sockets.length, 3);
    s.cleanup();
    assert.equal(s.timers.size, 0);
  });

  test(codec + ' allows HDMI wake but re-arms the first-frame timeout on normal status', () => {
    const s = mountWebrtc(codec);
    s.sockets[0].close();
    s.advance(1000);
    s.receiveStatus(types.VideoStatus.NoImage, 1);
    s.connect('connected', 2);
    s.advance(30000);
    assert.equal(s.retrying(), false);
    assert.equal(s.sockets.length, 2);
    s.receiveStatus(types.VideoStatus.Normal, 1);
    assert.equal(s.retrying(), true);
    s.advance(10000);
    s.receiveStatus(types.VideoStatus.Normal, 1);
    s.advance(11000);
    assert.equal(s.sockets.length, 3);
    s.connect('connected', 4);
    s.receiveStatus(types.VideoStatus.NoImage, 2);
    assert.equal(s.retrying(), false);
    s.receiveStatus(types.VideoStatus.Normal, 2);
    s.frame(4);
    assert.equal(s.retrying(), false);
    s.cleanup();
    assert.equal(s.timers.size, 0);
  });

  test(codec + ' retries once per failure, closes both peers and drops stale events', () => {
    const s = mountWebrtc(codec);
    s.connect('connected');
    s.connect('disconnected');
    s.advance(4999);
    s.connect('connected');
    s.advance(1000);
    assert.equal(s.sockets.length, 1);
    s.connect('disconnected');
    s.advance(5000);
    assert.equal(s.retrying(), true);
    assert.deepEqual(
      s.peers.map((p) => p.connectionState),
      ['closed', 'closed']
    );
    s.sockets[0].close();
    s.connect('failed');
    s.advance(1000);
    assert.equal(s.peers.length, 4);
    s.connect('connected', 2);
    s.frame(2);
    s.sockets[0].close(4001);
    s.connect('failed', 1);
    assert.equal(s.reloads(), 0);
    assert.equal(s.retrying(), false);
    s.advance(16000);
    assert.equal(s.sockets.length, 2);
    s.connect('failed', 3);
    s.cleanup();
    s.advance(60000);
    assert.equal(s.sockets.length, 2);
    assert.equal(s.timers.size, 0);
  });
  test(
    codec + ' replaces a hung startup and distinguishes static media from silent signaling',
    () => {
      const s = mountWebrtc(codec);
      s.advance(21000);
      assert.equal(s.sockets.length, 2);
      const socket = s.sockets[1];
      socket.open();
      s.connect('connected', 2);
      s.frame(2);
      for (let i = 0; i < 12; i++) {
        socket.receive({ event: 'heartbeat', data: '' });
        s.advance(10000);
      }
      assert.equal(s.sockets.length, 2);
      s.advance(11000);
      assert.equal(s.sockets.length, 3);
      s.cleanup();
    }
  );
  test(codec + ' cancels both channels on authentication expiry', () => {
    const s = mountWebrtc(codec);
    s.client.connect();
    s.sockets[1].open();
    s.sockets[0].close(4001);
    s.advance(90000);
    assert.equal(s.reloads(), 1);
    assert.equal(s.client.isConnected, false);
    assert.equal(s.sockets.length, 2);
    assert.equal(s.timers.size, 0);
    s.cleanup();
  });
}

test('input retries through long outages with a cap, then resets after stable success', () => {
  const { client, sockets, advance, timers } = environment();
  client.connect();
  for (const delay of [1, 2, 4, 8, 15, 15, 15]) {
    const count = sockets.length;
    sockets.at(-1).close();
    assert.equal(client.send(new Uint8Array([1, 4])), false);
    advance(delay * 1000 - 1);
    assert.equal(sockets.length, count);
    advance(1);
    assert.equal(sockets.length, count + 1);
  }
  const ws = sockets.at(-1);
  ws.open();
  assert.deepEqual(ws.sent.slice(1), [new Uint8Array([0, 1])]);
  advance(45000); // legacy input endpoint, no acknowledgements
  assert.equal(client.isConnected, true);
  ws.close();
  advance(1000);
  assert.notEqual(sockets.at(-1), ws);
  client.close();
  assert.equal(timers.size, 0);
});

test('sleep and visibility events refresh the probe before replacing an unresponsive input socket', () => {
  const { scope, client, sockets, advance, sleep } = environment();
  client.connect();
  const ws = sockets[0];
  ws.open();
  ws.receive({ type: 'heartbeat' });
  advance(10000);
  sleep(90000);
  advance(0);
  assert.equal(client.isConnected, true);
  scope.document.dispatchEvent(new Event('visibilitychange'));
  scope.window.dispatchEvent(new Event('pageshow'));
  assert.equal(sockets.length, 1);
  advance(10000);
  assert.equal(client.isConnected, false);
  scope.window.dispatchEvent(new Event('online'));
  assert.equal(sockets.length, 2);
  sockets[1].open();
  sockets[1].receive({ type: 'heartbeat' });
  ws.close(4002);
  advance(1500);
  assert.equal(client.isConnected, true);
  client.close();
  scope.window.dispatchEvent(new Event('online'));
  advance(60000);
  assert.equal(sockets.length, 2);
});

for (const code of [4001, 4002, 4003]) {
  test('input auth close ' + code + ' cancels an outstanding video retry', () => {
    const s = mountWebrtc('h265');
    s.client.connect();
    s.sockets[0].close();
    s.sockets[1].close(code);
    s.advance(60000);
    assert.equal(s.reloads(), 1);
    assert.equal(s.sockets.length, 2);
    s.cleanup();
  });
}

test('two simulated hours without input or picture changes do not recycle healthy sessions', () => {
  const s = mountWebrtc('h265');
  s.client.connect();
  const [video, input] = s.sockets;
  video.open();
  input.open();
  s.connect('connected');
  s.receiveStatus(types.VideoStatus.NoImage);
  for (let i = 0; i < 720; i++) {
    video.receive({ event: 'heartbeat', data: '' });
    input.receive({ type: 'heartbeat' });
    s.advance(10000);
  }
  assert.equal(s.sockets.length, 2);
  assert.equal(s.client.isConnected, true);
  assert.equal(s.retrying(), false);
  assert.equal(s.failed(), false);
  assert.equal(video.sent.length, 721);
  assert.equal(input.sent.length, 722); // One viewer hello, then the same probes.
  s.client.close();
  s.cleanup();
  assert.equal(s.timers.size, 0);
});

test('ICE failure retires one attempt, even when followed by a peer and socket failure', () => {
  const s = mountWebrtc('h264');
  s.connect('connected');
  s.peers[0].iceConnectionState = 'failed';
  s.peers[0].oniceconnectionstatechange();
  s.connect('failed');
  s.sockets[0].close();
  s.advance(1000);
  assert.equal(s.sockets.length, 2);
  s.cleanup();
});

test('a mode switch cancels a scheduled retry, including on subsequent wake', () => {
  const s = mountWebrtc('h265');
  s.sockets[0].close();
  assert.equal(s.retrying(), true);
  s.cleanup();
  s.scope.window.dispatchEvent(new Event('online'));
  s.scope.document.dispatchEvent(new Event('resume'));
  s.advance(60000);
  assert.equal(s.sockets.length, 1);
  assert.equal(s.retrying(), false);
  assert.equal(s.timers.size, 0);
});

test('input recovery preserves volume and does not repeat capture or jiggler starts', () => {
  const { client, sockets, advance } = environment();
  const refs = [];
  const preferences = { microphone: true, webcam: true, volume: true, mouseJiggler: true };
  const calls = [];
  let session = 0;
  let index = 0;
  let effects = [];
  let mounted = false;
  const { ConnectFeatures } = loadModule('src/pages/desktop/connect-features.tsx', {
    react: {
      createContext: () => ({ Provider: 'Provider' }),
      useRef(value) {
        return (refs[index++] ??= { current: value });
      },
      useState: () => [
        session,
        (next) => {
          session = next;
        }
      ],
      useEffect(effect) {
        effects.push(effect);
      }
    },
    jotai: {
      useStore: () => ({ set: () => preferences }),
      useAtomValue: (atom) => atom,
      useSetAtom: () => () => calls.push('volume')
    },
    '@/lib/feedback.tsx': {},
    '@/lib/localstorage.ts': { getSavedVideoVolume: () => 72 },
    '@/lib/video.ts': { isWebrtcMode: () => true },
    '@/lib/websocket.ts': { client },
    '@/jotai/screen.ts': {},
    '@/jotai/settings.ts': { connectStartsAtom: preferences, connectPreferencesAtom: preferences },
    '@/hooks/useMouseJiggler.ts': {
      useMouseJiggler: () => ({ update: () => calls.push('jiggler') })
    },
    './menu/webcam.tsx': {
      useWebcamShare: () => ({ enabled: true, start: () => calls.push('webcam') })
    },
    './microphone-context.tsx': {
      useMicrophone: () => ({
        canEnable: true,
        disable() {},
        interrupt() {},
        resume() {},
        requestEnable: () => calls.push('mic')
      })
    }
  });
  function render() {
    index = 0;
    effects = [];
    ConnectFeatures({});
    const subscribe = effects.shift();
    if (!mounted) subscribe();
    mounted = true;
    effects.forEach((effect) => effect());
  }
  render();
  client.connect();
  sockets[0].open();
  render();
  assert.deepEqual(calls, ['volume', 'mic', 'webcam', 'jiggler']);
  sockets[0].close();
  render();
  advance(1000);
  sockets[1].open();
  render();
  assert.deepEqual(calls, ['volume', 'mic', 'webcam', 'jiggler']);
  client.close();
});

test('input retries identify the same viewer before the first probe and never reuse another tab', () => {
  const a = environment();
  const other = environment();
  for (const s of [a, other]) {
    s.client.connect();
    s.sockets[0].open();
  }
  const [hello, probe] = a.sockets[0].sent;
  assert.equal(hello.length, 21);
  assert.equal(hello[0], 5);
  assert.deepEqual(probe, new Uint8Array([0, 1]));
  assert.notDeepEqual(hello.slice(1, 17), other.sockets[0].sent[0].slice(1, 17));
  a.sockets[0].receive({ type: 'heartbeat' });
  a.advance(21000); // Miss a reply, then reconnect.
  a.sockets[1].open();
  const [retry, nextProbe] = a.sockets[1].sent;
  assert.deepEqual(retry.slice(0, 17), hello.slice(0, 17));
  assert.equal(new DataView(hello.buffer).getUint32(17), 1);
  assert.equal(new DataView(retry.buffer).getUint32(17), 2);
  assert.deepEqual(nextProbe, probe);
  assert.equal(a.client.isConnected, false);
  a.client.close();
  other.client.close();
});

test('input replacement must answer its first probe if the appliance already supports replies', () => {
  const s = environment();
  s.client.connect();
  s.sockets[0].open();
  s.sockets[0].receive({ type: 'heartbeat' });
  s.sockets[0].close();
  s.advance(1000);
  s.sockets[1].open();
  assert.equal(s.client.isConnected, false);
  assert.equal(s.client.send(new Uint8Array([1, 42])), false);
  s.advance(12000);
  assert.equal(s.sockets.length, 3);
  s.sockets[2].open();
  s.sockets[1].receive({ type: 'heartbeat' });
  assert.equal(s.client.isConnected, false);
  s.sockets[2].receive({ type: 'heartbeat' });
  assert.equal(s.client.isConnected, true);
  s.client.close();
});

for (const codec of ['h264', 'h265']) {
  test(
    codec + ' a paused background viewer never requests an explicit mode change on retry',
    () => {
      const s = mountWebrtc(codec);
      assert.equal(s.sockets[0].resume, '');
      s.connect('connected');
      s.scope.document.hidden = true;
      s.receiveStatus(types.VideoStatus.InconsistentVideoMode);
      s.sockets[0].close();
      s.advance(1000);
      assert.equal(s.sockets[1].resume, 'paused');
      s.cleanup();
    }
  );

  test(
    codec + ' audio failure requests one audio ICE restart and leaves healthy video alone',
    () => {
      const s = mountWebrtc(codec);
      s.sockets[0].open();
      s.connect('connected');
      s.frame();
      let restarts = 0;
      const audio = s.peers[1];
      audio.signalingState = 'stable';
      audio.restartIce = () => restarts++;
      s.connect('disconnected', 1);
      s.advance(5000);
      audio.iceConnectionState = 'failed';
      audio.oniceconnectionstatechange();
      s.connect('failed', 1);
      assert.equal(restarts, 1);
      assert.equal(s.peers[0].connectionState, 'connected');
      assert.equal(s.retrying(), false);
      s.connect('connected', 1);
      s.connect('failed', 1);
      assert.equal(restarts, 2);
      s.cleanup();
    }
  );

  test(
    codec +
      ' Direct waits for a newly rendered frame, rejects stale decoder events and handles sleep',
    () => {
      const s = environment();
      const values = new Map([[atoms.videoParametersAtom, { scale: 1 }]]);
      const hooks = createHooks(values);
      const canvas = { dataset: {}, transferControlToOffscreen: () => ({}) };
      let worker;
      class Worker {
        events = [];
        constructor() {
          worker = this;
        }
        postMessage(event) {
          this.events.push(event.type);
        }
        terminate() {}
        draw(generation) {
          this.onmessage({ data: { type: 'first_frame', generation } });
        }
      }
      let refs = 0;
      const { Direct } = loadModule(
        'src/pages/desktop/screen/direct.tsx',
        {
          react: {
            ...hooks.react,
            useRef: (current) => ({ current: refs++ === 0 ? canvas : current })
          },
          jotai: hooks.jotai,
          '@/api/stream.ts': {
            [codec === 'h264' ? 'directH264' : 'directH265']: (resume) =>
              Object.assign(new s.Socket(), { resume })
          },
          '@/types': types,
          '@/lib/connection-recovery.ts': s.recovery,
          '@/lib/screen-crop.ts': {},
          '@/jotai/screen.ts': atoms,
          './direct.worker.ts?worker': { __esModule: true, default: Worker },
          './screen-viewport.tsx': { ScreenViewport: 'ScreenViewport' },
          './use-screen-layout.ts': { useScreenLayout: () => ({}) },
          './video-status.ts': videoStatus
        },
        s.scope
      );
      Direct({ codec });
      const cleanup = hooks.effects[0]();
      s.sockets[0].open();
      worker.draw(1);
      s.sockets[0].close();
      assert.ok(worker.events.includes('close'));
      s.advance(1000);
      assert.equal(s.sockets[1].resume, '1');
      s.sockets[1].open();
      s.sockets[1].receive({ event: 'video-status', data: String(types.VideoStatus.Normal) });
      worker.draw(1);
      assert.equal(values.get(atoms.videoReconnectingAtom), true);
      worker.draw(2);
      assert.equal(values.get(atoms.videoReconnectingAtom), false);
      const noImage = { event: 'video-status', data: String(types.VideoStatus.NoImage) };
      const normal = { event: 'video-status', data: String(types.VideoStatus.Normal) };
      // The worker only announces the first frame once per connection.
      s.sockets[1].receive(noImage);
      s.sockets[1].receive(normal);
      assert.equal(values.get(atoms.videoReconnectingAtom), false);
      s.sockets[1].close();
      s.advance(2000);
      const sleeping = s.sockets[2];
      sleeping.open();
      sleeping.receive(noImage);
      assert.equal(values.get(atoms.videoReconnectingAtom), false);
      // Keep heartbeats healthy throughout sleep and a stalled wake.
      const tick = () => {
        sleeping.onmessage({ data: 'heartbeat' });
        s.advance(10000);
      };
      tick();
      tick();
      assert.equal(sleeping.readyState, s.Socket.OPEN);
      sleeping.receive(normal);
      assert.equal(values.get(atoms.videoReconnectingAtom), true);
      tick();
      assert.equal(sleeping.readyState, s.Socket.OPEN);
      sleeping.receive(normal); // Repeated status must not extend the deadline.
      tick();
      s.advance(1000);
      assert.equal(s.sockets.length, 4);
      const retry = s.sockets[3];
      assert.equal(retry.resume, '1');
      retry.open();
      retry.receive(noImage);
      retry.receive(normal);
      worker.draw(3);
      assert.equal(values.get(atoms.videoReconnectingAtom), true);
      worker.draw(4);
      assert.equal(values.get(atoms.videoReconnectingAtom), false);
      cleanup();
      assert.equal(s.timers.size, 0);
    }
  );
}

test('capture recovery is one-shot, permission-checked, device-specific and cancellable', async () => {
  const { scope, sleep } = environment();
  const auth = new AbortController();
  let state = 'granted';
  scope.navigator.permissions = { query: async () => ({ state }) };
  const { CaptureResume } = loadModule(
    'src/lib/capture-resume.ts',
    {
      './auth-session.ts': { authSessionEnd: auth.signal }
    },
    scope
  );
  const track = {
    readyState: 'live',
    enabled: true,
    getSettings: () => ({ deviceId: 'selected-device' })
  };
  for (const name of ['camera', 'microphone']) {
    const intent = new CaptureResume();
    assert.equal(await intent.take(name), undefined);
    intent.remember(track);
    assert.equal(await intent.take(name), 'selected-device');
    assert.equal(await intent.take(name), undefined);
    intent.remember(track);
    const pending = intent.take(name);
    intent.cancel();
    assert.equal(await pending, undefined);
    intent.remember(track);
    sleep(61000);
    assert.equal(await intent.take(name), undefined);
    state = 'prompt';
    intent.remember(track);
    assert.equal(await intent.take(name), undefined);
    state = 'granted';
    intent.remember({ ...track, readyState: 'ended' });
    assert.equal(await intent.take(name), undefined);
  }
  const intent = new CaptureResume();
  intent.remember(track);
  auth.abort();
  assert.equal(await intent.take('camera'), undefined);
});

test('recovery suspends toolbar HID and HTTP paste without consuming pending text', async () => {
  const s = environment();
  const router = loadModule(
    'src/lib/input-router.ts',
    {
      '@/lib/websocket.ts': {
        client: s.client,
        MessageEvent: { InputRouter: 3 }
      }
    },
    { performance: { now: () => 1 } }
  );
  const suspension = loadModule('src/lib/input-suspension.ts', { '@/lib/input-router.ts': router });
  const submitted = [];
  const { Paste } = loadModule('src/pages/desktop/menu/keyboard/paste.tsx', {
    react: {
      useState: (initial) => [initial === '' ? 'pending' : initial, () => {}],
      useRef: () => ({})
    },
    jotai: { useSetAtom: () => () => {} },
    antd: { Input: { TextArea: 'TextArea' }, Button: 'Button', Modal: 'Modal' },
    clsx: { __esModule: true, default: () => '' },
    'lucide-react': {},
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@/api/hid': {
      paste: async (text) => {
        submitted.push(text);
        return { code: 0 };
      }
    },
    '@/lib/input-suspension.ts': suspension,
    '@/jotai/keyboard.ts': {}
  });
  const submit = Paste().props.children[1].props.children.at(-1).props.children.props.onClick;
  s.client.connect();
  s.sockets[0].open();
  const release = suspension.suspendInput('viewer-connection');
  submit();
  assert.equal(
    router.inputRouter.sendKeyboard(router.InputSource.VirtualKeyboard, new Uint8Array(8)),
    false
  );
  assert.equal(
    router.inputRouter.sendAbsolutePointer(router.InputSource.VirtualPointer, 0, 0.5, 0.5, 1),
    false
  );
  release();
  assert.deepEqual(submitted, []);
  submit();
  assert.deepEqual(submitted, ['pending']);
  assert.equal(
    router.inputRouter.sendKeyboard(router.InputSource.VirtualKeyboard, new Uint8Array(8)),
    true
  );
  s.client.close();
});
