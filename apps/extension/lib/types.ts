export interface NativeMessage {
  id: string;
  type: 'request' | 'response' | 'event';
  method?: string;
  params?: Record<string, unknown>;
  result?: Record<string, unknown>;
  error?: {
    code: string;
    message: string;
    data: Record<string, unknown>;
  };
}

export interface PingRequest extends NativeMessage {
  method: 'ping';
  params: {};
}

export interface PingResponse extends NativeMessage {
  result?: {
    extensionVersion: string;
    chromeVersion: string;
  };
}

export interface HelloMessage {
  type: 'hello';
  extensionId: string;
  version: string;
}

export interface TreeGetRequest extends NativeMessage {
  method: 'tree.get';
  params: {
    subtreePath?: string;
  };
}

export interface TreeGetResponse extends NativeMessage {
  result?: {
    tree: BookmarkTreeNode[];
    counts: {
      folders: number;
      bookmarks: number;
      total: number;
      uniqueUrls: number;
    };
    schemaVersion: string;
    snapshotId: string;
  };
}

export interface BookmarkTreeNode {
  id: string;
  parentId: string | null;
  index: number;
  title: string;
  url?: string;
  dateAdded?: string;
  dateModified?: string;
  children?: BookmarkTreeNode[];
}