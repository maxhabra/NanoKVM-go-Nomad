import { authSessionEnd } from './auth-session.ts';

// Short-lived, in-memory intent only. A manual stop or a newer capture
// invalidates even a permission check that is already in flight.
export class CaptureResume {
  private pending?: { deviceId: string; until: number };

  remember(track: MediaStreamTrack | null) {
    if (!track || track.readyState !== 'live' || !track.enabled) return;
    const deviceId = track.getSettings().deviceId;
    if (deviceId) this.pending = { deviceId, until: Date.now() + 60_000 };
  }

  cancel() {
    this.pending = undefined;
  }

  async take(name: 'microphone' | 'camera') {
    const pending = this.pending;
    if (!pending || authSessionEnd.aborted) return;
    try {
      const permission = await navigator.permissions.query({ name } as Parameters<
        typeof navigator.permissions.query
      >[0]);
      if (
        this.pending !== pending ||
        authSessionEnd.aborted ||
        permission.state !== 'granted' ||
        Date.now() >= pending.until
      )
        return;
      return pending.deviceId;
    } catch {
      // Permission cannot be verified. Leave the device off.
      return;
    } finally {
      if (this.pending === pending) this.cancel();
    }
  }
}
