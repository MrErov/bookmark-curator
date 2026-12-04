import { defineConfig } from 'wxt';

export default defineConfig({
  manifest: {
    name: 'Bookmark Curator',
    version: '__VERSION__',
    manifest_version: 3,
    background: {
      service_worker: 'background.ts',
      type: 'module',
    },
    permissions: ['nativeMessaging'],
    host_permissions: [],
  },
});