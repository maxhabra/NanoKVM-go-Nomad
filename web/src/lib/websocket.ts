import { IMessageEvent, w3cwebsocket as W3cWebSocket } from 'websocket';

import { getBaseUrl } from '@/lib/service.ts';

import { maintainConnection, type ConnectionAttempt } from './connection-recovery.ts';

type MessageHandler = (message: IMessageEvent) => void;
type SendData = number[] | ArrayBuffer | Uint8Array;
export type WsConnectionState = 'connecting' | 'open' | 'closed';
type ConnectionStateHandler = (state: WsConnectionState) => void;

export enum MessageEvent {
  Heartbeat = 0,
  Keyboard = 1,
  Mouse = 2,
  InputRouter = 3,
  InputCaptureDebug = 4,
  ViewerHello = 5
}

interface WsClientOptions {
  url?: string;
}

export class WsClient {
  private readonly url: string;
  // Keep this in memory so even a duplicated tab gets a separate input session.
  private readonly viewerId = crypto.getRandomValues(new Uint8Array(16));
  private generation = 0;
  private instance: W3cWebSocket | null = null;
  private stop?: () => void;
  private retrying = false;
  private acknowledgedBefore = false;
  private ready = false;

  private readonly eventHandlers = new Map<string, Set<MessageHandler>>();
  private readonly connectionStateHandlers = new Set<ConnectionStateHandler>();

  constructor(options: WsClientOptions = {}) {
    this.url = options.url ?? getBaseUrl('ws') + '/api/ws';
  }

  public connect(): void {
    if (this.stop) return;
    this.stop = maintainConnection(
      'input',
      (attempt) => this.createConnection(attempt),
      (retrying) => {
        this.retrying = retrying;
        if (retrying) this.notifyConnectionState('closed');
      }
    );
  }

  public close(): void {
    this.stop?.();
    this.stop = undefined;
    this.notifyConnectionState('closed');
  }

  public get isReconnecting() {
    return this.retrying;
  }

  public on(type: string, handler: MessageHandler): () => void {
    if (!this.eventHandlers.has(type)) {
      this.eventHandlers.set(type, new Set());
    }

    this.eventHandlers.get(type)!.add(handler);

    return () => {
      const handlers = this.eventHandlers.get(type);
      if (handlers) {
        handlers.delete(handler);
        if (handlers.size === 0) {
          this.eventHandlers.delete(type);
        }
      }
    };
  }

  public onConnectionState(handler: ConnectionStateHandler): () => void {
    this.connectionStateHandlers.add(handler);
    return () => this.connectionStateHandlers.delete(handler);
  }

  public off(type: string, handler?: MessageHandler): void {
    if (handler) {
      const handlers = this.eventHandlers.get(type);
      if (handlers) {
        handlers.delete(handler);
        if (handlers.size === 0) {
          this.eventHandlers.delete(type);
        }
      }
    } else {
      this.eventHandlers.delete(type);
    }
  }

  public send(data: SendData): boolean {
    if (!this.instance || !this.isConnected) {
      return false;
    }

    if (data instanceof ArrayBuffer || (data as unknown) instanceof Uint8Array) {
      this.instance.send(data);
    } else {
      this.instance.send(JSON.stringify(data));
    }

    return true;
  }

  public get isConnected(): boolean {
    return this.ready && this.instance?.readyState === W3cWebSocket.OPEN;
  }

  private createConnection(attempt: ConnectionAttempt) {
    this.notifyConnectionState('connecting');
    const generation = ++this.generation;
    const ws = new W3cWebSocket(this.url);
    this.instance = ws;
    ws.binaryType = 'arraybuffer';
    attempt.signal.addEventListener('abort', () => {
      this.ready = false;
      this.instance = null;
      if (ws.readyState === W3cWebSocket.OPEN || ws.readyState === W3cWebSocket.CONNECTING)
        ws.close();
    });
    const markReady = () => {
      if (attempt.signal.aborted || this.ready) return;
      this.ready = true;
      attempt.ready();
      this.notifyConnectionState('open');
    };
    ws.onopen = () => {
      if (attempt.signal.aborted) return;
      // Older servers ignore unknown events. Keep their [0, 1] probe unchanged.
      const hello = new Uint8Array(21);
      hello[0] = MessageEvent.ViewerHello;
      hello.set(this.viewerId, 1);
      new DataView(hello.buffer).setUint32(17, generation);
      try {
        ws.send(hello);
      } catch {
        attempt.fail('viewer hello');
        return;
      }
      // Legacy appliances never reply. Once support is proven, a replacement
      // socket must demonstrate a working round trip before it accepts HID.
      attempt.heartbeat(
        () => ws.send(new Uint8Array([MessageEvent.Heartbeat, 1])),
        this.acknowledgedBefore
      );
      if (!this.acknowledgedBefore) markReady();
    };
    ws.onclose = attempt.closed;
    ws.onmessage = (message) => {
      if (attempt.signal.aborted) return;
      try {
        const data = JSON.parse(message.data as string);
        if (data.type === 'heartbeat') {
          this.acknowledgedBefore = true;
          attempt.acknowledge();
          markReady();
        } else this.eventHandlers.get(data.type)?.forEach((handler) => handler(message));
      } catch {
        console.warn('[viewer] invalid input message');
      }
    };
  }

  private notifyConnectionState(state: WsConnectionState): void {
    this.connectionStateHandlers.forEach((handler) => handler(state));
  }
}

export const client = new WsClient();
