// The app page: main menu, tabs with the work area, and the message bar.

import { initBackNavigation } from "../components/backnav.ts";
import { initCommandBar } from "../components/commandbar.ts";
import { initMainMenu } from "../components/menu.ts";
import { initMessageBar } from "../components/messagebar.ts";
import { goBack, initTabs, openFunction, openObject, reloadTabs } from "../components/tabs.ts";
import { initTasksBell } from "../components/tasks.ts";
import { takeRecordLink } from "../core/deeplink.ts";
import { initFavorites } from "../core/favorites.ts";
import { initCommandHistory } from "../core/history.ts";
import { initPreferences } from "../core/preferences.ts";
import { initScratchpad } from "../core/scratchpad.ts";

// The user's settings first: everything after formats by them.
initPreferences();
initFavorites();
initScratchpad();
initCommandHistory();
initMessageBar();
initMainMenu();
// Opened by a link to a record (core/deeplink.ts): open it.
initTabs(takeRecordLink());
initBackNavigation({ back: () => goBack(), reload: reloadTabs });
// Ctrl+E: open a function, with its list's simple search prefilled and the
// saved view and filter named (-v, -f), else the list's defaults
// (funcview.ts); with -e, a function of the list runs on the objects named.
initCommandBar({
  openFunction: (item, { search, view, filter }, run) =>
    openFunction(item, { ...(search ? { search } : {}), request: { ...(view ? { view } : {}), ...(filter ? { filter } : {}) } }, run),
  openObject,
});
// The bell of My tasks: opens the list.
initTasksBell((item) => openFunction(item));
// Changed settings (settings.ts): show every tab anew in the new format.
document.addEventListener("yawms:preferences", reloadTabs);
