import { defineBackground } from 'wxt/utils/define-background';
import { connect, sendPing } from '../lib/host';

export default defineBackground(() => {
  connect();

  // Ping on browser action click (for manual testing)
  chrome.action.onClicked.addListener(async () => {
    const resp = await sendPing();
    console.log('[Bookmark Curator] Ping response:', resp);
  });
});