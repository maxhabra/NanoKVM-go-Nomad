import type { w3cwebsocket } from 'websocket';

import type { ConnectionAttempt } from '@/lib/connection-recovery.ts';

import {
  parseStreamEvent,
  parseVideoStatusUpdate,
  type VideoStatusUpdate
} from './video-status.ts';

interface Session {
  socket: w3cwebsocket;
  registerAudioTransport: (peer: RTCPeerConnection, sender: RTCRtpSender) => () => void;
  video: HTMLVideoElement | null;
  audioTrack: (track: MediaStreamTrack) => void;
  status: (update: VideoStatusUpdate) => void;
  connected: () => void;
}

export function openWebrtcSession(attempt: ConnectionAttempt, session: Session) {
  const { socket } = session;
  const { signal, fail } = attempt;
  let unregister: (() => void) | undefined;
  signal.addEventListener('abort', () => {
    unregister?.();
    if (socket.readyState === WebSocket.CONNECTING || socket.readyState === WebSocket.OPEN) {
      socket.close();
    }
  });

  function send(event: string, data: string) {
    if (signal.aborted) return;
    try {
      socket.send(JSON.stringify({ event, data }));
    } catch {
      fail('signaling send');
    }
  }

  let hasFrame = false;
  let expectsVideo = true;
  let ready = false;

  function checkReady() {
    if (signal.aborted || ready || video.peer.connectionState !== 'connected') return;
    if (expectsVideo && !hasFrame) return;
    ready = true;
    attempt.ready();
    session.connected();
  }

  function createPeer(kind: 'video' | 'audio') {
    const peer = new RTCPeerConnection({
      iceServers: [{ urls: ['stun:stun.l.google.com:19302'] }]
    });
    const pending: RTCIceCandidate[] = [];
    let grace: ReturnType<typeof setTimeout> | undefined;
    let offering = false;
    let audioRestarted = false;
    function peerFailure(reason: string) {
      if (signal.aborted) return;
      if (kind === 'video') return fail('video ' + reason);
      // Audio is optional. Try one ICE restart on its own transport.
      // If that fails, keep video and keyboard/mouse usable.
      if (audioRestarted || peer.signalingState !== 'stable' || !peer.restartIce) return;
      audioRestarted = true;
      offering = false;
      try {
        peer.restartIce();
      } catch {
        console.warn('[viewer] audio restart unavailable');
      }
    }
    signal.addEventListener('abort', () => {
      clearTimeout(grace);
      peer.close();
    });

    peer.oniceconnectionstatechange = () => {
      if (peer.iceConnectionState === 'failed') peerFailure('ICE failed');
    };
    peer.onconnectionstatechange = () => {
      if (signal.aborted) return;
      const state = peer.connectionState;
      if (state === 'disconnected') {
        grace ??= setTimeout(() => peerFailure('disconnected'), 5000);
        return;
      }
      if (state === 'failed' || state === 'closed') {
        peerFailure(state);
      } else if (state === 'connected') {
        clearTimeout(grace);
        grace = undefined;
        audioRestarted = false;
        if (kind === 'video') checkReady();
      }
    };
    peer.ontrack = ({ track }) => {
      if (signal.aborted || track.kind !== kind) return;
      if (kind === 'audio') return session.audioTrack(track);
      const element = session.video;
      if (!element) return;
      const stream = new MediaStream([track]);
      // ICE and ontrack can both succeed before any video has decoded.
      // loadeddata also works when a background tab isn't painting frames.
      element.addEventListener(
        'loadeddata',
        () => {
          if (
            element.srcObject !== stream ||
            element.readyState < 2 ||
            !element.videoWidth ||
            !element.videoHeight
          )
            return;
          hasFrame = true;
          checkReady();
        },
        { signal, once: true }
      );
      element.srcObject = stream;
    };
    peer.onicecandidate = ({ candidate }) => {
      if (candidate) send(kind + '-candidate', JSON.stringify(candidate));
    };
    peer.onnegotiationneeded = async () => {
      if (signal.aborted || offering || peer.signalingState !== 'stable') return;
      offering = true;
      try {
        const offer = await peer.createOffer();
        if (signal.aborted) return;
        await peer.setLocalDescription(offer);
        send(kind + '-offer', JSON.stringify(peer.localDescription));
      } catch {
        peerFailure('offer');
      }
    };

    function add(candidate: RTCIceCandidate) {
      // A single bad ICE candidate need not prevent other routes succeeding.
      void peer.addIceCandidate(candidate).catch(() => {});
    }
    return {
      peer,
      async answer(data: RTCSessionDescription) {
        if (peer.signalingState !== 'have-local-offer') return;
        try {
          await peer.setRemoteDescription(data);
          if (signal.aborted) return;
          offering = false;
          pending.splice(0).forEach(add);
        } catch {
          peerFailure('answer');
        }
      },
      candidate(data: RTCIceCandidate) {
        if (!data?.candidate) return;
        if (peer.remoteDescription) add(data);
        else pending.push(data);
      }
    };
  }

  const video = createPeer('video');
  const audio = createPeer('audio');
  socket.onclose = attempt.closed;
  socket.onopen = () => {
    if (signal.aborted) return;
    try {
      video.peer.addTransceiver('video', { direction: 'recvonly' });
      attempt.heartbeat(() => send('heartbeat', ''));
    } catch {
      return fail('media setup');
    }
    try {
      const { sender } = audio.peer.addTransceiver('audio', { direction: 'sendrecv' });
      unregister = session.registerAudioTransport(audio.peer, sender);
    } catch {
      console.warn('[viewer] audio transport unavailable');
    }
  };
  socket.onmessage = ({ data }) => {
    if (signal.aborted) return;
    const msg = parseStreamEvent(data);
    if (!msg) return;
    if (msg.event === 'heartbeat') return attempt.acknowledge();
    const status = parseVideoStatusUpdate(msg);
    if (status) {
      session.status(status);
      // Allow wake input with no HDMI signal. If that status was cached,
      // returning to normal must still wait for this attempt's first frame.
      if (status.isPlaying && !expectsVideo && ready && !hasFrame) {
        ready = false;
        attempt.waitForVideo();
      }
      expectsVideo = status.isPlaying;
      checkReady();
      return;
    }
    if (!msg.data) return;
    try {
      const payload = JSON.parse(msg.data);
      switch (msg.event) {
        case 'video-answer':
          return void video.answer(new RTCSessionDescription(payload));
        case 'audio-answer':
          return void audio.answer(new RTCSessionDescription(payload));
        case 'video-candidate':
          return video.candidate(new RTCIceCandidate(payload));
        case 'audio-candidate':
          return audio.candidate(new RTCIceCandidate(payload));
      }
    } catch {
      if (!msg.event.startsWith('audio-')) fail('invalid signaling message');
    }
  };
}
