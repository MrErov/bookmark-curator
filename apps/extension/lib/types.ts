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