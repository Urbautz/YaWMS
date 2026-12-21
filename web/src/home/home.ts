// The app page: main menu, tabs with the work area, and the message bar.

import { initBackNavigation } from "../components/backnav.ts";
import { initCommandBar } from "../components/commandbar.ts";
import { initMainMenu } from "../components/menu.ts";
import { initMessageBar } from "../components/messagebar.ts";
import { goBack, initTabs, openFunction, openObject, reloadTabs } from "../components/tabs.ts";
import { takeRecordLink } from "../core/deeplink.ts";
import { initFavorites } from "../core/favorites.ts";
import { initPreferences } from "../core/preferences.ts";
import { initScratchpad } from "../core/scratchpad.ts";

// The user's settings first: everything after formats by them.
initPreferences();
initFavorites();
initScratchpad();
initMessageBar();
initMainMenu();
// Opened by a link to a record (core/deeplink.ts): open it.
initTabs(takeRecordLink());
initBackNavigation({ back: () => goBack(), reload: reloadTabs });
// Ctrl+E: open a function, with its list's simple search prefilled.
initCommandBar({
  openFunction: (item, search) => openFunction(item, search ? { search } : undefined),
  openObject,
});
// Changed settings (settings.ts): show every tab anew in the new format.
document.addEventListener("yawms:preferences", reloadTabs);
