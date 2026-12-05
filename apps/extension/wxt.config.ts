import { defineConfig } from 'wxt';

export default defineConfig({
  manifest: {
    name: 'Bookmark Curator',
    manifest_version: 3,
    background: {
      service_worker: 'background.ts',
      type: 'module',
    },
    permissions: ['nativeMessaging', 'bookmarks'],
    host_permissions: [],
  },
});