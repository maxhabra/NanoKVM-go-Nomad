import { authSessionEnd, handleAuthSessionClose } from './auth-session.ts';

const retryDelays = [1000, 2000, 4000, 8000, 15000];
const heartbeatMs = 10000;
const stableMs = 15000;

export interface ConnectionAttempt {
  signal: AbortSignal;
  resuming: boolean;
  ready(): void;
  waitForVideo(): void;
  fail(reason: string): void;
  closed(event: { code: number }): void;
  heartbeat(send: () => void, requireReply?: boolean): void;
  acknowledge(): void;
}

// Each attempt owns its sockets, peers and timers. Abort synchronously before
// scheduling a replacement so late callbacks cannot tear down the new session.
export function maintainConnection(
  channel: 'input' | 'h264' | 'h265' | 'h264-direct' | 'h265-direct',
  connect: (attempt: ConnectionAttempt) => void,
  recovering: (active: boolean) => void
) {
  let current: AbortController | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let attempts = 0;
  let stopped = false;
  let interruptedAt: number | undefined;
  let probe: (() => void) | undefined;
  let lastWake: { event: string; at: number } | undefined;

  function start() {
    if (stopped || current) return;
    clearTimeout(retry);
    retry = undefined;
    const controller = new AbortController();
    const { signal } = controller;
    current = controller;
    let stable: ReturnType<typeof setTimeout> | undefined;
    let heartbeat: ReturnType<typeof setTimeout> | undefined;
    let lastReply: number | undefined;
    let lastProbe = Date.now();
    let awaiting = false;
    let expectReply = false;
    const startWatchdog = () => setTimeout(() => fail('startup timeout'), 20000);
    let startup = startWatchdog();

    signal.addEventListener('abort', () => {
      clearTimeout(startup);
      clearTimeout(stable);
      clearTimeout(heartbeat);
      probe = undefined;
    });

    function fail(reason: string) {
      if (signal.aborted) return;
      const delay = retryDelays[Math.min(attempts++, retryDelays.length - 1)];
      interruptedAt ??= Date.now();
      // Keep repeated outages quiet. Never log events, payloads, addresses or SDP.
      if (attempts <= retryDelays.length) {
        console.warn('[viewer] reconnecting', {
          channel,
          reason,
          attempt: attempts,
          delay,
          heartbeatAgeMs: lastReply === undefined ? null : Date.now() - lastReply,
          lastWake: lastWake?.event,
          sinceWakeMs: lastWake && Date.now() - lastWake.at,
          hidden: document.hidden,
          online: navigator.onLine,
          time: new Date().toISOString()
        });
      }
      controller.abort();
      recovering(true);
      current = undefined;
      if (!stopped) retry = setTimeout(start, delay);
    }

    function ready() {
      if (signal.aborted) return;
      clearTimeout(startup);
      if (interruptedAt !== undefined) {
        console.info('[viewer] recovered', {
          channel,
          attempts,
          elapsedMs: Date.now() - interruptedAt
        });
        interruptedAt = undefined;
      }
      recovering(false);
      stable ??= setTimeout(() => {
        attempts = 0;
      }, stableMs);
    }

    const attempt: ConnectionAttempt = {
      signal,
      resuming: interruptedAt !== undefined,
      ready,
      waitForVideo() {
        // HDMI woke before this attempt ever produced a frame.
        if (signal.aborted) return;
        clearTimeout(stable);
        stable = undefined;
        clearTimeout(startup);
        startup = startWatchdog();
        recovering(true);
      },
      fail,
      closed(event) {
        if (signal.aborted) return;
        if (handleAuthSessionClose(event)) stop();
        else fail('socket close ' + event.code);
      },
      heartbeat(send, requireReply = true) {
        if (signal.aborted) return;
        // Legacy input servers accept probes but never echo them. Enforce a
        // response there only once this particular socket has acknowledged.
        expectReply = requireReply;
        const tick = (fresh: boolean) => {
          if (signal.aborted) return;
          clearTimeout(heartbeat);
          const now = Date.now();
          const overdue = now - lastProbe > 2 * heartbeatMs;
          if (overdue) lastWake = { event: 'delayed timer', at: now };
          if (awaiting && expectReply && !fresh && !overdue) {
            fail('heartbeat timeout');
            return;
          }
          // A suspended page can wake with both its timeout and reply queued.
          // Give it one fresh probe instead of measuring the sleep as packet loss.
          lastProbe = now;
          awaiting = true;
          try {
            send();
          } catch {
            fail('heartbeat send');
          }
          if (!signal.aborted) heartbeat = setTimeout(() => tick(false), heartbeatMs);
        };
        probe = () => tick(true);
        probe();
      },
      acknowledge() {
        if (signal.aborted) return;
        lastReply = Date.now();
        expectReply = true;
        awaiting = false;
      }
    };
    try {
      connect(attempt);
    } catch {
      fail('connection setup');
    }
  }

  function resume(event: Event) {
    if (stopped) return;
    lastWake = { event: event.type, at: Date.now() };
    if (retry !== undefined) start();
    else probe?.();
  }
  function visible(event: Event) {
    if (!document.hidden) resume(event);
  }
  function stop() {
    if (stopped) return;
    stopped = true;
    clearTimeout(retry);
    current?.abort();
    window.removeEventListener('online', resume);
    window.removeEventListener('pageshow', resume);
    document.removeEventListener('visibilitychange', visible);
    document.removeEventListener('resume', resume);
    authSessionEnd.removeEventListener('abort', stop);
    recovering(false);
  }

  if (!authSessionEnd.aborted) {
    authSessionEnd.addEventListener('abort', stop);
    window.addEventListener('online', resume);
    window.addEventListener('pageshow', resume);
    document.addEventListener('visibilitychange', visible);
    document.addEventListener('resume', resume);
    start();
  }
  return stop;
}
