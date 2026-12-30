import { webrtcH264, webrtcH265 } from '@/api/stream.ts';
import { maintainConnection } from '@/lib/connection-recovery.ts';
import { client } from '@/lib/websocket.ts';
import { openWebrtcSession } from '@/pages/desktop/screen/webrtc-session.ts';

const codec = location.search.slice(1);
const log = (...args) => console.log('[probe]', ...args);
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const command = (path) => fetch('/' + path, { method: 'POST' });
async function until(condition, timeout = 5000) {
  const start = Date.now();
  while (!condition()) {
    if (Date.now() - start > timeout) throw Error('Timeout waiting for ' + condition);
    await wait(100);
  }
}

// Keep ICE host-only in both directions. Explicitly require the chosen codec
// so an H.265 test cannot silently pass via VP8 fallback.
const Native = window.RTCPeerConnection;
window.RTCPeerConnection = class extends Native {
  constructor() {
    super({ iceServers: [] });
  }
};
const codecs = RTCRtpSender.getCapabilities('video').codecs.filter(
  (c) => c.mimeType.toLowerCase() === 'video/' + codec
);
const canvas = document.createElement('canvas');
const context = canvas.getContext('2d');
setInterval(() => {
  context.fillStyle = 'hsl(' + (Date.now() % 360) + ',80%,50%)';
  context.fillRect(0, 0, canvas.width, canvas.height);
}, 100);
const track = canvas.captureStream(10).getVideoTracks()[0];
const element = document.querySelector('video');
const frames = () => element.getVideoPlaybackQuality().totalVideoFrames;

function attachSyntheticPeer(socket, signal, withholdVideo) {
  const peers = {};
  signal.addEventListener('abort', () => Object.values(peers).forEach((peer) => peer.close()));
  socket.addEventListener('message', async (event) => {
    if (signal.aborted) return;
    const message = JSON.parse(event.data);
    const [kind, op] = message.event.split('-');
    if (op === 'candidate') {
      await peers[kind].addIceCandidate(JSON.parse(message.data));
      return;
    }
    if (op !== 'offer') return;
    const peer = (peers[kind] = new Native({ iceServers: [] }));
    if (kind === 'video') {
      const sender = peer.addTrack(track);
      if (withholdVideo) {
        await sender.replaceTrack(null);
        peer.onconnectionstatechange = () => {
          if (peer.connectionState === 'connected') stalledAt = Date.now();
        };
      }
    }
    await peer.setRemoteDescription(JSON.parse(message.data));
    if (kind === 'video') peer.getTransceivers()[0].setCodecPreferences(codecs);
    await peer.setLocalDescription(await peer.createAnswer());
    if (peer.iceGatheringState !== 'complete')
      await new Promise((resolve) => {
        peer.onicegatheringstatechange = () => {
          if (peer.iceGatheringState === 'complete') resolve();
        };
      });
    if (!signal.aborted)
      socket.send(
        JSON.stringify({ event: kind + '-answer', data: JSON.stringify(peer.localDescription) })
      );
  });
}

let attempts = 0,
  stalledAt = 0,
  videos = 0,
  inputs = 0,
  videoUp = false;
async function advancing() {
  await until(() => videoUp && client.isConnected, 40000);
  await wait(400);
  const before = frames();
  await until(() => frames() > before + 5);
  log(codec, 'frames', before, '->', frames(), 'input opens', inputs, 'video connects', videos);
}

async function run() {
  if (!codecs.length) throw Error('Chrome does not support sending ' + codec);
  client.onConnectionState((state) => {
    if (state === 'open') inputs++;
  });
  client.connect();
  const stop = maintainConnection(
    codec,
    (attempt) => {
      const resume = attempt.resuming ? '1' : '';
      const socket = codec === 'h264' ? webrtcH264(resume) : webrtcH265(resume);
      attachSyntheticPeer(socket, attempt.signal, ++attempts === 2);
      attempt.signal.addEventListener('abort', () => {
        videoUp = false;
        element.srcObject = null;
      });
      openWebrtcSession(attempt, {
        socket,
        registerAudioTransport: () => () => {},
        status() {},
        video: element,
        audioTrack() {},
        connected() {
          videos++;
          videoUp = true;
        }
      });
    },
    () => {}
  );
  await advancing();
  await command('video');
  await until(() => !videoUp);
  // Keep ICE and signaling healthy, but never deliver media on this retry.
  await until(() => stalledAt);
  await wait(12000);
  log(codec, 'connected without media', frames(), 'frames, ready', videoUp);
  if (frames() || videoUp || !client.isConnected) throw Error('Recovered without video');
  await advancing();
  if (attempts !== 3) throw Error('Missing first-frame timeout');
  if (inputs !== 1 || videos !== 2) throw Error('Duplicate or collateral disconnect');
  await command('input');
  await until(() => !client.isConnected);
  if (client.send(new Uint8Array([1, 99]))) throw Error('Offline input accepted');
  await advancing();
  if (inputs !== 2 || videos !== 2) throw Error('Input-only recovery failed');
  await command('both');
  await until(() => !client.isConnected && !videoUp);
  await advancing();
  if (inputs !== 3 || videos !== 3) throw Error('Combined recovery failed');
  client.send(new Uint8Array([1, 42]));
  await command('silent');
  // Each heartbeat runs on its own clock. One channel may already be back
  // before the other detects the missing replies.
  await until(() => videos === 4 && inputs === 4, 27000);
  await advancing();
  document.dispatchEvent(new Event('resume'));
  window.dispatchEvent(new Event('online'));
  await wait(500);
  await advancing();
  if (inputs !== 4 || videos !== 4) throw Error('Healthy channels replaced on resume');
  stop();
  client.close();
  await wait(1500);
  if (videoUp || client.isConnected) throw Error('Cancellation failed');
  await command('pass');
}

run().catch((error) => {
  log(error.message);
  return command('fail');
});
