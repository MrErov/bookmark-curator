import type { PingRequest, PingResponse, NativeMessage, HelloMessage } from './types';

const HOST_NAME = 'com.bookmarkcurator.host';

export let port: chrome.runtime.Port | null = null;
export let pendingRequests = new Map<string, (response: PingResponse) => void>();

export function connect(): void {
  if (port) {
    return;
  }
  try {
    port = chrome.runtime.connectNative(HOST_NAME);
    port.onMessage.addListener(handleMessage);
    port.onDisconnect.addListener(handleDisconnect);
    console.log('[Bookmark Curator] Connected to native host');

    // Send hello message with extension ID and version (required by US-003 host)
    const hello: HelloMessage = {
      type: 'hello',
      extensionId: chrome.runtime.id,
      version: chrome.runtime.getManifest().version,
    };
    port.postMessage(hello);
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e);
    if (msg.includes('Specified native messaging host not found')) {
      console.error('[Bookmark Curator] Native host not registered. Run `bmk register --extension-id <id>`');
    } else if (msg.includes('Failed to connect')) {
      console.error('[Bookmark Curator] Native host executable not found or not executable');
    } else {
      console.error('[Bookmark Curator] Failed to connect to native host:', msg);
    }
    port = null;
  }
}

export function handleMessage(msg: NativeMessage): void {
  if (msg.type === 'response' && msg.id && pendingRequests.has(msg.id)) {
    const resolve = pendingRequests.get(msg.id)!;
    pendingRequests.delete(msg.id);
    resolve(msg as PingResponse);
  }
}

export function handleDisconnect(): void {
  if (chrome.runtime.lastError) {
    console.warn('[Bookmark Curator] Port disconnected:', chrome.runtime.lastError.message);
  } else {
    console.log('[Bookmark Curator] Port disconnected');
  }
  port = null;
  // Reject all pending requests
  for (const [, reject] of pendingRequests) {
    reject({
      id: '',
      type: 'response',
      error: { code: 'E_NO_BRIDGE', message: 'Native messaging port closed', data: {} },
    } as PingResponse);
  }
  pendingRequests.clear();
}

export async function sendPing(): Promise<PingResponse> {
  if (!port) {
    connect();
    if (!port) {
      return {
        id: '',
        type: 'response',
        error: { code: 'E_NO_BRIDGE', message: 'Native host not connected', data: {} },
      };
    }
  }
  const id = `req-${Date.now()}-${Math.random().toString(36).slice(2)}`;
  const request: PingRequest = { id, type: 'request', method: 'ping', params: {} };
  return new Promise((resolve) => {
    pendingRequests.set(id, resolve);
    port!.postMessage(request);
    // Timeout after 5 seconds
    setTimeout(() => {
      if (pendingRequests.has(id)) {
        pendingRequests.delete(id);
        resolve({
          id,
          type: 'response',
          error: { code: 'E_TIMEOUT', message: 'Ping timeout', data: {} },
        });
      }
    }, 5000);
  });
}