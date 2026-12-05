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

  it('connects to native host on load', async () => {
    const { connect } = await import('../lib/host');
    connect();

    expect(mockRuntime.connectNative).toHaveBeenCalledWith('com.bookmark_curator.host');
    expect(port.onMessage.addListener).toHaveBeenCalled();
    expect(port.onDisconnect.addListener).toHaveBeenCalled();
  });

  it('sends hello message on connect', async () => {
    const { connect } = await import('../lib/host');
    connect();

    const helloCall = port.postMessage.mock.calls.find((call: any[]) =>
      call[0].type === 'hello'
    );
    expect(helloCall).toBeDefined();
    expect(helloCall[0]).toEqual({
      type: 'hello',
      extensionId: 'test-extension-id',
      version: '0.1.0',
    });
  });
});

// Mock Chrome bookmarks API
const mockBookmarks = {
  getTree: vi.fn(),
  getChildren: vi.fn(),
  get: vi.fn(),
  search: vi.fn(),
};

// @ts-expect-error - extending global chrome mock
global.chrome.bookmarks = mockBookmarks;

describe('Bookmark List/Get/Search', () => {
  let port: ReturnType<typeof createMockPort>;

  beforeEach(async () => {
    vi.clearAllMocks();
    vi.resetModules();
    port = createMockPort();
    mockRuntime.connectNative.mockReturnValue(port);
    mockRuntime.lastError = null;
    mockBookmarks.getTree.mockResolvedValue([]);
    mockBookmarks.getChildren.mockResolvedValue([]);
    mockBookmarks.get.mockResolvedValue([]);
    mockBookmarks.search.mockResolvedValue([]);

    // Connect to set up the port
    const { connect } = await import('../lib/host');
    connect();
  });

  afterEach(() => {
    vi.resetModules();
  });

  it('handleList returns children with counts for valid folderId', async () => {
    const mockChildren = [
      { id: '1', parentId: '0', index: 0, title: 'Folder 1', url: undefined, dateAdded: 123 },
      { id: '2', parentId: '0', index: 1, title: 'Bookmark 1', url: 'https://example.com', dateAdded: 124 },
      { id: '3', parentId: '0', index: 2, title: 'Bookmark 2', url: 'https://test.com', dateAdded: 125 },
    ];
    mockBookmarks.get.mockResolvedValue([{ id: '0', parentId: null, index: 0, title: 'Bookmarks Bar', url: undefined }]);
    mockBookmarks.getChildren.mockResolvedValue(mockChildren);

    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-list-1',
      type: 'request',
      method: 'list',
      params: { folderId: '0' },
    } as any);

    await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalled());

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-list-1')[0];
    expect(response.type).toBe('response');
    expect(response.result).toBeDefined();
    expect(response.result.children).toHaveLength(3);
    expect(response.result.counts).toEqual({ folders: 1, bookmarks: 2, total: 3 });
    expect(mockBookmarks.get).toHaveBeenCalledWith('0');
    expect(mockBookmarks.getChildren).toHaveBeenCalledWith('0');
  });

  it('handleList returns error when folderId is missing', async () => {
    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-list-2',
      type: 'request',
      method: 'list',
      params: {},
    } as any);

    await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalled());

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-list-2')[0];
    expect(response.type).toBe('response');
    expect(response.error).toBeDefined();
    expect(response.error.code).toBe('E_CHROME');
    expect(response.error.message).toContain('folderId is required');
  });

  it('handleList returns error for non-existent folderId', async () => {
    mockBookmarks.get.mockResolvedValue([]);

    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-list-3',
      type: 'request',
      method: 'list',
      params: { folderId: 'nonexistent' },
    } as any);

    await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalled());

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-list-3')[0];
    expect(response.type).toBe('response');
    expect(response.error).toBeDefined();
    expect(response.error.code).toBe('E_CHROME');
    expect(response.error.message).toContain('Bookmark not found');
  });

  it('handleList returns error for non-folder folderId', async () => {
    mockBookmarks.get.mockResolvedValue([{ id: '123', parentId: '0', index: 0, title: 'Bookmark', url: 'https://example.com' }]);

    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-list-4',
      type: 'request',
      method: 'list',
      params: { folderId: '123' },
    } as any);

    await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalled());

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-list-4')[0];
    expect(response.type).toBe('response');
    expect(response.error).toBeDefined();
    expect(response.error.code).toBe('E_CHROME');
    expect(response.error.message).toContain('not a folder: 123');
  });

  it('handleGet returns bookmark node for valid id', async () => {
    const mockNode = { id: '123', parentId: '0', index: 0, title: 'Test Bookmark', url: 'https://example.com', dateAdded: 123 };
    mockBookmarks.get.mockResolvedValue([mockNode]);

    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-get-1',
      type: 'request',
      method: 'get',
      params: { id: '123' },
    } as any);

    await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalled());

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-get-1')[0];
    expect(response.type).toBe('response');
    expect(response.result).toBeDefined();
    expect(response.result.node).toEqual({
      id: '123',
      parentId: '0',
      index: 0,
      title: 'Test Bookmark',
      url: 'https://example.com',
      dateAdded: '123',
    });
    expect(mockBookmarks.get).toHaveBeenCalledWith('123');
  });

  it('handleGet returns error when id is missing', async () => {
    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-get-2',
      type: 'request',
      method: 'get',
      params: {},
    } as any);

    await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalled());

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-get-2')[0];
    expect(response.type).toBe('response');
    expect(response.error).toBeDefined();
    expect(response.error.code).toBe('E_CHROME');
    expect(response.error.message).toContain('id is required');
  });

  it('handleGet returns error when bookmark not found', async () => {
    mockBookmarks.get.mockResolvedValue([]);

    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-get-3',
      type: 'request',
      method: 'get',
      params: { id: 'nonexistent' },
    } as any);

    await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalled());

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-get-3')[0];
    expect(response.type).toBe('response');
    expect(response.error).toBeDefined();
    expect(response.error.code).toBe('E_CHROME');
    expect(response.error.message).toContain('Bookmark not found');
  });

  it('handleSearch returns matches with total count', async () => {
    const mockMatches = [
      { id: '1', parentId: '0', index: 0, title: 'Result 1', url: 'https://a.com', dateAdded: 123 },
      { id: '2', parentId: '0', index: 1, title: 'Result 2', url: 'https://b.com', dateAdded: 124 },
      { id: '3', parentId: '0', index: 2, title: 'Result 3', url: 'https://c.com', dateAdded: 125 },
    ];
    mockBookmarks.search.mockResolvedValue(mockMatches);

    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-search-1',
      type: 'request',
      method: 'search',
      params: { query: 'test', limit: 2 },
    } as any);

    await vi.waitFor(() =>
      port.postMessage.mock.calls.some((call: any[]) => call[0].id === 'req-search-1')
    );

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-search-1')[0];
    expect(response.type).toBe('response');
    expect(response.result).toBeDefined();
    expect(response.result.matches).toHaveLength(2);
    expect(response.result.total).toBe(3);
    expect(response.result.matches[0].node.id).toBe('1');
    expect(response.result.matches[0].node.title).toBe('Result 1');
    expect(response.result.matches[0].parentPath).toBeNull();
    expect(mockBookmarks.search).toHaveBeenCalledTimes(1);
    expect(mockBookmarks.search).toHaveBeenCalledWith({ query: 'test' });
  });

  it('handleSearch clamps limit between 1 and 200', async () => {
    const manyMatches = Array.from({ length: 201 }, (_, i) => ({
      id: String(i + 1),
      parentId: '0',
      index: i,
      title: `Result ${i + 1}`,
      url: `https://example.com/${i + 1}`,
      dateAdded: 123,
    }));
    mockBookmarks.search.mockResolvedValue(manyMatches);

    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-search-2',
      type: 'request',
      method: 'search',
      params: { query: 'test', limit: 500 },
    } as any);

    await vi.waitFor(() =>
      port.postMessage.mock.calls.some((call: any[]) => call[0].id === 'req-search-2')
    );

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-search-2')[0];
    expect(response.result.matches).toHaveLength(200);
    expect(response.result.total).toBe(201);
    expect(mockBookmarks.search).toHaveBeenCalledTimes(1);
    expect(mockBookmarks.search).toHaveBeenCalledWith({ query: 'test' });
  });

  it('handleSearch returns error when query is empty', async () => {
    const { handleMessage } = await import('../lib/host');

    handleMessage({
      id: 'req-search-3',
      type: 'request',
      method: 'search',
      params: { query: '   ', limit: 50 },
    } as any);

    await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalled());

    const response = port.postMessage.mock.calls.find((call: any[]) => call[0].id === 'req-search-3')[0];
    expect(response.type).toBe('response');
    expect(response.error).toBeDefined();
    expect(response.error.code).toBe('E_CHROME');
    expect(response.error.message).toContain('query must not be empty');
  });
});
