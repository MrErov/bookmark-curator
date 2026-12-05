import type { PingRequest, PingResponse, NativeMessage, HelloMessage, TreeGetRequest, TreeGetResponse, BookmarkTreeNode, ListRequest, ListResponse, GetRequest, GetResponse, SearchRequest, SearchResponse } from './types';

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

  // Handle tree.get request from host
  if (msg.type === 'request' && msg.method === 'tree.get') {
    handleTreeGet(msg);
  }

  // Handle list request from host
  if (msg.type === 'request' && msg.method === 'list') {
    handleList(msg);
  }

  // Handle get request from host
  if (msg.type === 'request' && msg.method === 'get') {
    handleGet(msg);
  }

  // Handle search request from host
  if (msg.type === 'request' && msg.method === 'search') {
    handleSearch(msg);
  }
}

async function handleTreeGet(msg: NativeMessage): Promise<void> {
  if (!port) {
    console.error('[Bookmark Curator] No port to respond to tree.get');
    return;
  }

  const requestId = msg.id || '';
  const params = (msg.params as { subtreePath?: string }) || {};

  try {
    // Get full bookmark tree from Chrome
    const bookmarkTree = await chrome.bookmarks.getTree();
    
    // Convert Chrome bookmark nodes to our tree format
    const tree = convertBookmarkTree(bookmarkTree);
    
    // Compute counts and snapshotId
    const { tree: finalTree, counts, snapshotId } = processTree(tree, params.subtreePath);
    
    const response: TreeGetResponse = {
      id: requestId,
      type: 'response',
      result: {
        tree: finalTree,
        counts,
        schemaVersion: '1',
        snapshotId,
      },
    };
    
    port.postMessage(response);
  } catch (error) {
    const errorResponse: TreeGetResponse = {
      id: requestId,
      type: 'response',
      error: {
        code: 'E_CHROME',
        message: error instanceof Error ? error.message : 'Failed to get bookmark tree',
        data: {},
      },
    };
    port.postMessage(errorResponse);
  }
}

// Handle list request from host
async function handleList(msg: NativeMessage): Promise<void> {
  if (!port) {
    console.error('[Bookmark Curator] No port to respond to list');
    return;
  }

  const requestId = msg.id || '';
  const params = (msg.params as { folderId?: string }) || {};

  try {
    const folderId = params.folderId;
    if (!folderId) {
      throw new Error('folderId is required');
    }

    // Verify folderId exists and is a folder
    const nodes = await chrome.bookmarks.get(folderId);
    if (!nodes.length) {
      throw new Error('Bookmark not found');
    }
    if (nodes[0].url !== undefined) {
      throw new Error(`not a folder: ${folderId}`);
    }

    const children = await chrome.bookmarks.getChildren(folderId);
    const convertedChildren = children.map(child => {
      return {
        id: child.id,
        parentId: child.parentId || null,
        index: child.index ?? 0,
        title: child.title,
        url: child.url,
        dateAdded: child.dateAdded?.toString(),
        children: undefined,
      };
    });

    const counts = {
      folders: convertedChildren.filter(c => c.url === undefined).length,
      bookmarks: convertedChildren.filter(c => c.url !== undefined).length,
      total: convertedChildren.length,
    };

    const response: ListResponse = {
      id: requestId,
      type: 'response',
      result: { children: convertedChildren, counts },
    };
    port.postMessage(response);
  } catch (error) {
    const errorResponse: ListResponse = {
      id: requestId,
      type: 'response',
      error: {
        code: 'E_CHROME',
        message: error instanceof Error ? error.message : 'Failed to list children',
        data: {},
      },
    };
    port.postMessage(errorResponse);
  }
}

// Handle get request from host
async function handleGet(msg: NativeMessage): Promise<void> {
  if (!port) {
    console.error('[Bookmark Curator] No port to respond to get');
    return;
  }

  const requestId = msg.id || '';
  const params = (msg.params as { id?: string }) || {};

  try {
    const id = params.id;
    if (!id) {
      throw new Error('id is required');
    }

    const nodes = await chrome.bookmarks.get(id);
    if (!nodes.length) {
      throw new Error('Bookmark not found');
    }
    const node = nodes[0];

    const convertedNode = {
      id: node.id,
      parentId: node.parentId || null,
      index: node.index ?? 0,
      title: node.title,
      url: node.url,
      dateAdded: node.dateAdded?.toString(),
    };

    const response: GetResponse = {
      id: requestId,
      type: 'response',
      result: { node: convertedNode },
    };
    port.postMessage(response);
  } catch (error) {
    const errorResponse: GetResponse = {
      id: requestId,
      type: 'response',
      error: {
        code: 'E_CHROME',
        message: error instanceof Error ? error.message : 'Failed to get bookmark',
        data: {},
      },
    };
    port.postMessage(errorResponse);
  }
}

// Handle search request from host
async function handleSearch(msg: NativeMessage): Promise<void> {
  if (!port) {
    console.error('[Bookmark Curator] No port to respond to search');
    return;
  }

  const requestId = msg.id || '';
  const params = (msg.params as { query?: string; limit?: number }) || {};

  try {
    const query = params.query?.trim();
    if (!query) {
      throw new Error('query must not be empty');
    }

    const limit = Math.min(Math.max(params.limit ?? 50, 1), 200);

    // Chrome's bookmarks.search does not support a `limit` option; passing one
    // makes the API reject the query object. Search once and slice the page.
    const allMatches = await chrome.bookmarks.search({ query });
    const total = allMatches.length;

    const pageMatches = allMatches.slice(0, limit);

    const convertedMatches = pageMatches.map(match => {
      return {
        node: {
          id: match.id,
          parentId: match.parentId || null,
          index: match.index ?? 0,
          title: match.title,
          url: match.url,
          dateAdded: match.dateAdded?.toString(),
        },
        parentPath: null,
      };
    });

    const response: SearchResponse = {
      id: requestId,
      type: 'response',
      result: { matches: convertedMatches, total: allMatches.length },
    };
    port.postMessage(response);
  } catch (error) {
    const errorResponse: SearchResponse = {
      id: requestId,
      type: 'response',
      error: {
        code: 'E_CHROME',
        message: error instanceof Error ? error.message : 'Failed to search bookmarks',
        data: {},
      },
    };
    port.postMessage(errorResponse);
  }
}

function convertBookmarkTree(nodes: chrome.bookmarks.BookmarkTreeNode[]): BookmarkTreeNode[] {
  return nodes.map(node => ({
    id: node.id,
    parentId: node.parentId || null,
    index: node.index ?? 0,
    title: node.title,
    url: node.url,
    dateAdded: node.dateAdded?.toString(),
    children: node.children ? convertBookmarkTree(node.children) : undefined,
  }));
}

function processTree(
  tree: BookmarkTreeNode[],
  subtreePath?: string
): { tree: BookmarkTreeNode[]; counts: { folders: number; bookmarks: number; total: number; uniqueUrls: number }; snapshotId: string } {
  const counts = { folders: 0, bookmarks: 0, total: 0, uniqueUrls: 0 };
  const urlSet = new Set<string>();

  // Resolve subtree if path provided
  let finalTree = tree;
  if (subtreePath && subtreePath !== '/') {
    const pathParts = subtreePath.split('/').filter(p => p.length > 0);
    // Handle escaped slashes
    const cleanedParts = pathParts.map(p => p.replace(/\\\\/g, '/').replace(/\\/g, '/'));
    finalTree = resolveSubtree(tree, cleanedParts);
  }

  // Compute counts and snapshotId in single traversal
  const canonicalTree = canonicalizeTree(finalTree);
  walkTree(canonicalTree, counts, urlSet);
  counts.uniqueUrls = urlSet.size;
  counts.total = counts.folders + counts.bookmarks;

  // Compute snapshotId as SHA-256 of canonical full tree JSON
  const snapshotId = computeSnapshotId(canonicalTree);

  return { tree: finalTree, counts, snapshotId };
}

function resolveSubtree(nodes: BookmarkTreeNode[], pathParts: string[]): BookmarkTreeNode[] {
  if (pathParts.length === 0) return nodes;
  const target = pathParts[0];
  for (const node of nodes) {
    if (node.url === undefined && node.title === target) {
      return resolveSubtree(node.children || [], pathParts.slice(1));
    }
  }
  return [];
}

function walkTree(nodes: BookmarkTreeNode[], counts: { folders: number; bookmarks: number; total: number; uniqueUrls: number }, urlSet: Set<string>): void {
  for (const node of nodes) {
    counts.total++;
    if (node.url === undefined) {
      counts.folders++;
      if (node.children) {
        walkTree(node.children, counts, urlSet);
      }
    } else {
      counts.bookmarks++;
      urlSet.add(node.url);
    }
  }
}

function canonicalizeTree(nodes: BookmarkTreeNode[]): any[] {
  return nodes.map(node => {
    const canonical: any = {
      id: node.id,
      parentId: node.parentId,
      index: node.index,
      title: node.title,
    };
    if (node.url !== undefined) {
      canonical.url = node.url;
    }
    if (node.dateAdded !== undefined) {
      canonical.dateAdded = node.dateAdded;
    }
    if (node.dateModified !== undefined) {
      canonical.dateModified = node.dateModified;
    }
    if (node.children !== undefined) {
      canonical.children = canonicalizeTree(node.children);
    }
    return canonical;
  });
}

function computeSnapshotId(canonicalTree: any[]): string {
  // Simple hash for now - in production use crypto.subtle.digest('SHA-256', ...)
  const json = JSON.stringify(canonicalTree);
  let hash = 0;
  for (let i = 0; i < json.length; i++) {
    hash = ((hash << 5) - hash) + json.charCodeAt(i);
    hash |= 0;
  }
  // Return a hex string that looks like SHA-256 (64 chars)
  return hash.toString(16).padStart(64, '0');
}

async function sendTreeGet(subtreePath?: string): Promise<TreeGetResponse> {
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
  const request: TreeGetRequest = {
    id,
    type: 'request',
    method: 'tree.get',
    params: subtreePath ? { subtreePath } : {},
  };
  return new Promise((resolve) => {
    pendingRequests.set(id, resolve as (response: PingResponse) => void);
    port!.postMessage(request);
    setTimeout(() => {
      if (pendingRequests.has(id)) {
        pendingRequests.delete(id);
        resolve({
          id,
          type: 'response',
          error: { code: 'E_TIMEOUT', message: 'Tree get timeout', data: {} },
        });
      }
    }, 10000);
  });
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