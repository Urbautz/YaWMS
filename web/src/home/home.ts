// The app page: main menu, tabs with the work area, and the message bar.

import { initBackNavigation } from "../components/backnav.ts";
import { initMainMenu } from "../components/menu.ts";
import { initMessageBar } from "../components/messagebar.ts";
import { goBack, initTabs, reloadTabs } from "../components/tabs.ts";

initMessageBar();
initMainMenu();
initTabs();
initBackNavigation({ back: () => goBack(), reload: reloadTabs });
