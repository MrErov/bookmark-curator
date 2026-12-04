import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

// Mock Chrome APIs
const createMockPort = () => ({
  onMessage: { addListener: vi.fn() },
  onDisconnect: { addListener: vi.fn() },
  postMessage: vi.fn(),
  disconnect: vi.fn(),
});

const mockRuntime = {
  connectNative: vi.fn(),
  lastError: null,
  onConnectExternal: { addListener: vi.fn() },
  id: 'test-extension-id',
  getManifest: vi.fn().mockReturnValue({ version: '0.1.0' }),
};

const mockAction = {
  onClicked: { addListener: vi.fn() },
};

// @ts-expect-error - mocking global chrome
global.chrome = {
  runtime: mockRuntime,
  action: mockAction,
};

describe('Background Native Messaging', () => {
  let port: ReturnType<typeof createMockPort>;

  beforeEach(() => {
    vi.clearAllMocks();
    vi.resetModules();
    port = createMockPort();
    mockRuntime.connectNative.mockReturnValue(port);
    mockRuntime.lastError = null;
  });

  afterEach(() => {
    vi.resetModules();
  });

  it('connects to native host on startup', async () => {
    const { connect } = await import('../lib/host');
    connect();
    expect(mockRuntime.connectNative).toHaveBeenCalledWith('com.bookmarkcurator.host');
  });

  it('handles ping response from host', async () => {
    const { pendingRequests, handleMessage } = await import('../lib/host');
    const resolve = vi.fn();
    pendingRequests.set('req-1', resolve);

    handleMessage({
      id: 'req-1',
      type: 'response',
      result: { extensionVersion: '0.1.0', chromeVersion: '131.0.0.0' },
    } as any);

    expect(resolve).toHaveBeenCalledWith({
      id: 'req-1',
      type: 'response',
      result: { extensionVersion: '0.1.0', chromeVersion: '131.0.0.0' },
    });
  });

  it('rejects pending requests on disconnect', async () => {
    const { pendingRequests, handleDisconnect } = await import('../lib/host');
    const reject = vi.fn();
    pendingRequests.set('req-1', reject);

    handleDisconnect();

    expect(reject).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'response',
        error: expect.objectContaining({ code: 'E_NO_BRIDGE' }),
      })
    );
    expect(pendingRequests.size).toBe(0);
  });

  it('sendPing returns error when host not registered', async () => {
    mockRuntime.connectNative.mockImplementation(() => {
      throw new Error('Specified native messaging host not found');
    });

    const { sendPing } = await import('../lib/host');
    const result = await sendPing();

    expect(result).toEqual(
      expect.objectContaining({
        type: 'response',
        error: expect.objectContaining({ code: 'E_NO_BRIDGE' }),
      })
    );
  });

  it('sendPing returns error when host executable missing', async () => {
    mockRuntime.connectNative.mockImplementation(() => {
      throw new Error('Failed to connect: native host executable not found');
    });

    const { sendPing } = await import('../lib/host');
    const result = await sendPing();

    expect(result).toEqual(
      expect.objectContaining({
        type: 'response',
        error: expect.objectContaining({ code: 'E_NO_BRIDGE' }),
      })
    );
  });

  it('sendPing sends request and waits for response', async () => {
    const { pendingRequests, sendPing, handleMessage } = await import('../lib/host');

    const pingPromise = sendPing();

    // First call is hello, second is ping
    expect(port.postMessage).toHaveBeenCalledTimes(2);
    expect(port.postMessage.mock.calls[1]).toEqual([
      expect.objectContaining({ type: 'request', method: 'ping' })
    ]);

    const sentMessage = port.postMessage.mock.calls[1][0];
    handleMessage({
      id: sentMessage.id,
      type: 'response',
      result: { extensionVersion: '0.1.0', chromeVersion: '131.0.0.0' },
    } as any);

    const result = await pingPromise;
    expect(result).toEqual({
      id: sentMessage.id,
      type: 'response',
      result: { extensionVersion: '0.1.0', chromeVersion: '131.0.0.0' },
    });
  });

  it('sendPing times out after 5 seconds', async () => {
    vi.useFakeTimers();
    const { sendPing } = await import('../lib/host');

    const pingPromise = sendPing();
    // Hello is sent, but no response - should timeout
    vi.advanceTimersByTime(6000);
    const result = await pingPromise;

    expect(result).toEqual(
      expect.objectContaining({
        type: 'response',
        error: expect.objectContaining({ code: 'E_TIMEOUT' }),
      })
    );
    vi.useRealTimers();
  });
});