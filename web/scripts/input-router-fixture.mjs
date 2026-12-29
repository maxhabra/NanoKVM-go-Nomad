import { loadModule } from './test-module.mjs';

export function loadInputRouter() {
  const frames = [];
  const handlers = new Map();
  const connectionStateHandlers = [];
  const client = {
    send(frame) {
      frames.push(Uint8Array.from(frame));
      return true;
    },
    on(type, handler) {
      handlers.set(type, handler);
      return () => handlers.delete(type);
    },
    onConnectionState(handler) {
      connectionStateHandlers.push(handler);
      return () => {
        const index = connectionStateHandlers.indexOf(handler);
        if (index >= 0) connectionStateHandlers.splice(index, 1);
      };
    }
  };
  const router = loadModule(
    'src/lib/input-router.ts',
    { '@/lib/websocket.ts': { MessageEvent: { InputRouter: 3, InputCaptureDebug: 4 }, client } },
    { TextEncoder, performance: { now: () => 1234 } }
  );
  return { ...router, frames, handlers, connectionStateHandlers };
}
