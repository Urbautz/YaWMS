// The dialogs of the list actions that ask for parameters, by the name the
// server gives them (list.Action.Dialog).

import type { ActionDialog } from "../grid/types.ts";
import { assignHUTypesDialog } from "./assignhut.ts";

export const actionDialogs: Record<string, ActionDialog> = {
  assignHUTypes: assignHUTypesDialog,
};
