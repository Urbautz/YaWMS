// The app page: main menu, tabs with the work area, and the message bar.

import { initBackNavigation } from "../components/backnav.ts";
import { initMainMenu } from "../components/menu.ts";
import { initMessageBar } from "../components/messagebar.ts";
import { goBack, initTabs, reloadTabs } from "../components/tabs.ts";
import { initPreferences } from "../core/preferences.ts";

// The user's settings first: everything after formats by them.
initPreferences();
initMessageBar();
initMainMenu();
initTabs();
initBackNavigation({ back: () => goBack(), reload: reloadTabs });
// Changed settings (settings.ts): show every tab anew in the new format.
document.addEventListener("yawms:preferences", reloadTabs);
